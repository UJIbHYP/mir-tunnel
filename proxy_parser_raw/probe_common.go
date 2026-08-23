package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/proxy"
)

type probeResult struct {
	OK          bool
	MS          float64
	Mbps        float64
	ExitIP      string
	Country     string
	CountryCode string
	Why         string
}

func parseIpInfoJSON(body []byte) (exitIP, countryCode string) {
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return "", ""
	}
	var jr struct {
		IP      string `json:"ip"`
		Country string `json:"country"`
	}
	if err := json.Unmarshal(body, &jr); err != nil {
		return "", ""
	}
	ip := strings.TrimSpace(jr.IP)
	cc := strings.ToUpper(strings.TrimSpace(jr.Country))
	if len(cc) > 2 {
		cc = ""
	}
	return ip, cc
}

func readLogTail(path string, max int) string {
	b, err := os.ReadFile(path)
	if err != nil || len(b) == 0 {
		return ""
	}
	if len(b) > max {
		b = b[len(b)-max:]
	}
	return strings.TrimSpace(string(b))
}

func reserveProbeSocksPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port, nil
}

func reserveProbeAPIPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port, nil
}

func waitProbeSocksListen(ctx context.Context, socksPort int, until time.Time) bool {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(socksPort))
	for time.Now().Before(until) {
		if ctx.Err() != nil {
			return false
		}
		c, err := net.DialTimeout("tcp", addr, 30*time.Millisecond)
		if err == nil {
			_ = c.Close()
			return true
		}
		time.Sleep(40 * time.Millisecond)
	}
	return false
}

func socksHTTPTransport(socksPort int) (*http.Transport, error) {
	dialer, err := proxy.SOCKS5("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(socksPort)), nil, proxy.Direct)
	if err != nil {
		return nil, err
	}
	return &http.Transport{
		Dial:              dialer.Dial,
		ForceAttemptHTTP2: false,
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true,
			MinVersion:         tls.VersionTLS12,
		},
	}, nil
}

// probeHTTPViaSocks: GET test_urls и опциональный speed test через локальный SOCKS inbound.
// fallbackExitIP: при ipinfo 429 без ip в теле — подставить (обычно IP узла vless).
func probeHTTPViaSocks(ctx context.Context, tr *http.Transport, cfg *fileConfig, testTimeout time.Duration, speedLogPrefix, fallbackExitIP string) probeResult {
	testURLs := cfg.TestURLs
	if len(testURLs) == 0 {
		testURLs = []string{"https://ipinfo.io/json"}
	}
	client := &http.Client{Transport: tr, Timeout: testTimeout}

	var parts []string
	var best float64
	ok := false
	var exitIP, countryCode, country string
	for _, rawURL := range testURLs {
		u := strings.TrimSpace(rawURL)
		if u == "" {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			parts = append(parts, u+": build request: "+err.Error())
			continue
		}
		req.Header.Set("User-Agent", "Mozilla/5.0")
		req.Header.Set("Connection", "close")
		t0 := time.Now()
		resp, err := client.Do(req)
		if err != nil {
			parts = append(parts, u+": http via socks: "+err.Error())
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 32768))
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusTooManyRequests && isIpinfoTestURL(u) {
			ip, _ := parseIpInfoJSON(body)
			if ip == "" {
				ip = strings.TrimSpace(fallbackExitIP)
			}
			if ip != "" {
				ms := float64(time.Since(t0).Milliseconds())
				exitIP = ip
				countryCode = countryCodeIpinfoRateLimit
				country = countryCodeIpinfoRateLimit
				if !ok || ms < best {
					best = ms
				}
				ok = true
				debugf("%sipinfo 429 — узел OK, country=%s exit=%s", speedLogPrefix, countryCodeIpinfoRateLimit, ip)
				break
			}
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			tb := bytes.TrimSpace(body)
			snip := string(tb)
			if len(snip) > 200 {
				snip = snip[:200] + "…"
			}
			parts = append(parts, u+": "+fmt.Sprintf("http status %d body=%q", resp.StatusCode, snip))
			continue
		}
		ms := float64(time.Since(t0).Milliseconds())
		ip, cc := parseIpInfoJSON(body)
		if ip != "" {
			exitIP = ip
		}
		if cc != "" {
			countryCode = cc
			country = cc
		}
		if !ok || ms < best {
			best = ms
		}
		ok = true
		break
	}
	if !ok {
		if len(parts) == 0 {
			return probeResult{Why: "no test_urls"}
		}
		return probeResult{Why: strings.Join(parts, " | ")}
	}

	mbps := 0.0
	speedURL := strings.TrimSpace(cfg.SpeedTestURL)
	if speedURL != "" {
		maxSec := cfg.SpeedTestMaxSec
		if maxSec <= 0 {
			maxSec = 90
		}
		maxBytes := int64(cfg.SpeedTestMaxMiB * 1048576)
		if maxBytes <= 0 {
			maxBytes = 12 << 20
		}
		speedCtx, cancelSp := context.WithTimeout(ctx, time.Duration(maxSec*float64(time.Second)))
		defer cancelSp()
		sreq, err := http.NewRequestWithContext(speedCtx, http.MethodGet, speedURL, nil)
		if err == nil {
			sreq.Header.Set("User-Agent", "Mozilla/5.0")
			sreq.Header.Set("Connection", "close")
			slowClient := &http.Client{Transport: tr, Timeout: 0}
			t1 := time.Now()
			sresp, err := slowClient.Do(sreq)
			if err != nil {
				debugf("%sspeed test: %v", speedLogPrefix, err)
			} else {
				func() {
					defer sresp.Body.Close()
					if sresp.StatusCode < 200 || sresp.StatusCode >= 300 {
						debugf("%sspeed test: status %d", speedLogPrefix, sresp.StatusCode)
						return
					}
					n, _ := io.Copy(io.Discard, io.LimitReader(sresp.Body, maxBytes))
					dur := time.Since(t1).Seconds()
					if dur >= 0.01 && n > 0 {
						mbps = float64(n*8) / dur / 1e6
					}
					debugf("%sspeed test: %d bytes in %.2fs → %.2f Mbps", speedLogPrefix, n, dur, mbps)
				}()
			}
		}
	}
	return probeResult{OK: true, MS: best, Mbps: mbps, ExitIP: exitIP, Country: country, CountryCode: countryCode}
}
