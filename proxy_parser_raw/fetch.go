package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/proxy"
)

// readBindIfaceForFetch: env MIR_TUNNEL_OUTBOUND_IFACE или одна строка в <module>/.outbound_iface (пишет shell).
func readBindIfaceForFetch(moduleDir string) string {
	if s := strings.TrimSpace(os.Getenv("MIR_TUNNEL_OUTBOUND_IFACE")); s != "" {
		return s
	}
	mod := strings.TrimSpace(moduleDir)
	if mod == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(mod, ".outbound_iface"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// rewriteLoopbackDNSServer: Android /etc/resolv.conf часто указывает на stub ([::1]:53), который
// в контексте Magisk/до netd не слушает — lookup падает с "connection refused". Для запросов
// к публичным хостам безопасно слать DNS на DNS оператора (или 8.8.8.8) с тем же bind, что и TCP.
// DNS оператора читается из $MODULE/.carrier_dns (создаётся shell-скриптом из dumpsys connectivity).
var carrierDNS string // кэш, читается один раз
var carrierDNSOnce sync.Once

func readCarrierDNS() string {
	carrierDNSOnce.Do(func() {
		moduleDir := os.Getenv("MIR_TUNNEL_MODULE_DIR")
		if moduleDir == "" {
			return
		}
		data, err := os.ReadFile(filepath.Join(moduleDir, ".carrier_dns"))
		if err != nil {
			return
		}
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		for _, line := range lines {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			if ip := net.ParseIP(line); ip != nil && !ip.IsLoopback() {
				carrierDNS = line
				return
			}
		}
	})
	return carrierDNS
}

func rewriteLoopbackDNSServer(address string) string {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return address
	}
	isLoopback := false
	if strings.EqualFold(host, "localhost") {
		isLoopback = true
	} else if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		isLoopback = true
	}
	if !isLoopback {
		return address
	}
	// Приоритет: DNS оператора > 1.1.1.1 > 8.8.8.8
	if dns := readCarrierDNS(); dns != "" {
		return net.JoinHostPort(dns, port)
	}
	return net.JoinHostPort("1.1.1.1", port)
}

// directHTTPDialer: прямой TLS/HTTP с опциональным SO_BINDTODEVICE.
// Всегда PreferGo + подмена loopback DNS ([::1]:53 на Android) — и при plain HTTP через VPN (bind пустой).
func directHTTPDialer(bindIface string) *net.Dialer {
	d := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	iface := strings.TrimSpace(bindIface)
	if ctl := linuxBindToDeviceControl(iface); ctl != nil {
		d.Control = ctl
	}
	d.Resolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			addr := rewriteLoopbackDNSServer(address)
			inner := &net.Dialer{Timeout: 8 * time.Second}
			if ctl := linuxBindToDeviceControl(iface); ctl != nil {
				inner.Control = ctl
			}
			return inner.DialContext(ctx, network, addr)
		},
	}
	return d
}

func newHTTPClient(proxyURL string, timeout time.Duration, bindIface string) (*http.Client, error) {
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true,
			MinVersion:         tls.VersionTLS12,
		},
		// HTTP/2 через SOCKS/TLS часто ломается (ALPN, MITM); подписки — обычный GET.
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	if strings.TrimSpace(proxyURL) == "" {
		d := directHTTPDialer(strings.TrimSpace(bindIface))
		tr.DialContext = d.DialContext
		return &http.Client{Transport: tr, Timeout: timeout}, nil
	}
	u, err := url.Parse(proxyURL)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		tr.Proxy = http.ProxyURL(u)
	case "socks5", "socks5h":
		host := u.Host
		if !strings.Contains(host, ":") {
			host = net.JoinHostPort(host, "1080")
		}
		var auth *proxy.Auth
		if u.User != nil {
			pw, _ := u.User.Password()
			auth = &proxy.Auth{User: u.User.Username(), Password: pw}
		}
		socksDialer, err := proxy.SOCKS5("tcp", host, auth, proxy.Direct)
		if err != nil {
			return nil, err
		}
		directD := directHTTPDialer(strings.TrimSpace(bindIface))
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := socksDialer.Dial(network, addr)
			if err == nil {
				return conn, nil
			}
			return directD.DialContext(ctx, network, addr)
		}
	default:
		return nil, errUnsupportedProxyScheme
	}
	return &http.Client{Transport: tr, Timeout: timeout}, nil
}

// fetchBody loads a subscription URL. Любая ошибка (404, DNS, timeout, TLS) — пустой ответ,
// только [debug]; цикл не прерывается и в лог не срётся.
func fetchBody(ctx context.Context, client *http.Client, rawURL string) []byte {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		debugf("fetch ignore %s: request: %v", rawURL, err)
		return nil
	}
	req.Header.Set("User-Agent", "proxy_parser_raw/1")
	resp, err := client.Do(req)
	if err != nil {
		debugf("fetch ignore %s: %v", rawURL, err)
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, resp.Body)
		debugf("fetch ignore %s: HTTP %d", rawURL, resp.StatusCode)
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		debugf("fetch ignore %s: read body: %v", rawURL, err)
		return nil
	}
	return body
}

// probeSocksChain: один GET через тот же SOCKS/iface, что и загрузка подписок (проверка до /refresh).
func probeSocksChain(ctx context.Context, proxyURL, bindIface, targetURL string) error {
	if strings.TrimSpace(proxyURL) == "" {
		return fmt.Errorf("no fetch proxy URL (sing-box socks)")
	}
	client, err := newHTTPClient(proxyURL, 35*time.Second, bindIface)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "proxy_parser_raw/probe")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

// extractVlessLines: vless://, hy2://, hysteria2://, trojan:// (см. extractProxyLines).
func extractVlessLines(body []byte) []string {
	return extractProxyLines(body)
}

var errUnsupportedProxyScheme = errStr("unsupported proxy scheme (use http:// or socks5://)")

type errStr string

func (e errStr) Error() string { return string(e) }

// httpGetMaxBody: релизы sing-box/xray на GitHub (один артефакт).
const httpGetMaxBody = 600 << 20

// runHTTPGetToFile — прямой HTTPS без SOCKS (как curl к GitHub при «полном» VPN): тот же bind iface, что и у парсера на прямом HTTP.
func runHTTPGetToFile(ctx context.Context, moduleDir, rawURL, outPath string) error {
	bindIface := readBindIfaceForFetch(moduleDir)
	client, err := newHTTPClient("", 90*time.Second, bindIface)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "mir-tunnel-github-update")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, resp.Body)
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := io.Copy(f, io.LimitReader(resp.Body, httpGetMaxBody)); err != nil {
		_ = os.Remove(outPath)
		return err
	}
	return nil
}
