package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func buildXrayConfig(v *Vless, socksPort int, logLevel, bindIface string) (map[string]any, error) {
	if sc := strings.TrimSpace(v.Scheme); sc != "" && sc != schemeVless {
		return nil, fmt.Errorf("xray probe supports vless only, got %s", sc)
	}
	port, err := strconv.Atoi(strings.TrimSpace(v.Port))
	if err != nil {
		return nil, err
	}
	p := parseQuery(v.Params)
	encryption := p["encryption"]
	if encryption == "" {
		encryption = "none"
	}
	security := p["security"]
	if security == "" {
		security = "none"
	}
	sni := strings.TrimSpace(p["sni"])
	network := p["type"]
	if network == "" {
		network = "tcp"
	}

	user := map[string]any{"id": v.UUID, "encryption": encryption}
	if flow := strings.TrimSpace(p["flow"]); flow != "" {
		user["flow"] = flow
	}

	out := map[string]any{
		"log": map[string]any{"loglevel": logLevel},
		"inbounds": []any{map[string]any{
			"listen":   "127.0.0.1",
			"port":     socksPort,
			"protocol": "socks",
			"settings": map[string]any{"auth": "noauth", "udp": true},
		}},
		"outbounds": []any{map[string]any{
			"tag":      "proxy",
			"protocol": "vless",
			"settings": map[string]any{
				"vnext": []any{map[string]any{
					"address": v.Host,
					"port":    port,
					"users":   []any{user},
				}},
			},
			"streamSettings": map[string]any{"network": network},
		}},
	}
	ss := out["outbounds"].([]any)[0].(map[string]any)["streamSettings"].(map[string]any)

	if security == "tls" {
		ss["security"] = "tls"
		tls := map[string]any{}
		if sni != "" {
			tls["serverName"] = sni
		} else {
			tls["serverName"] = v.Host
		}
		if fp := strings.TrimSpace(p["fp"]); fp != "" {
			tls["fingerprint"] = fp
		}
		if alpn := strings.TrimSpace(p["alpn"]); alpn != "" {
			parts := strings.Split(alpn, ",")
			var al []any
			for _, a := range parts {
				a = strings.TrimSpace(a)
				if a != "" {
					al = append(al, a)
				}
			}
			if len(al) > 0 {
				tls["alpn"] = al
			}
		}
		allow := strings.ToLower(strings.TrimSpace(p["allowInsecure"]))
		if allow == "1" || allow == "true" || allow == "yes" {
			tls["allowInsecure"] = true
		}
		ss["tlsSettings"] = tls
	} else if security == "reality" {
		ss["security"] = "reality"
		rs := map[string]any{}
		if sni != "" {
			rs["serverName"] = sni
		} else {
			rs["serverName"] = v.Host
		}
		if pbk := strings.TrimSpace(p["pbk"]); pbk != "" {
			// Xray 1.26+ ожидает public key в realitySettings.password; publicKey — для старых сборок.
			rs["password"] = pbk
			rs["publicKey"] = pbk
		}
		sid := strings.TrimSpace(p["sid"])
		rs["shortId"] = sid
		fp := strings.TrimSpace(p["fp"])
		if fp == "" {
			fp = "chrome"
		}
		rs["fingerprint"] = fp
		if spx := strings.TrimSpace(p["spx"]); spx != "" {
			rs["spiderX"] = spx
		}
		ss["realitySettings"] = rs
	}

	switch network {
	case "tcp":
		if ht := strings.TrimSpace(p["headerType"]); ht != "" && ht != "none" {
			ss["tcpSettings"] = map[string]any{
				"header": map[string]any{"type": ht},
			}
		}
	case "ws":
		wsHost := strings.TrimSpace(p["host"])
		if wsHost == "" {
			wsHost = v.Host
		}
		wsPath := strings.TrimSpace(p["path"])
		if wsPath == "" {
			wsPath = "/"
		}
		ss["wsSettings"] = map[string]any{
			"path":    wsPath,
			"headers": map[string]any{"Host": wsHost},
		}
	case "http", "h2":
		ss["network"] = network
		hHost := strings.TrimSpace(p["host"])
		if hHost == "" {
			hHost = v.Host
		}
		hPath := strings.TrimSpace(p["path"])
		if hPath == "" {
			hPath = "/"
		}
		ss["httpSettings"] = map[string]any{
			"path": hPath,
			"host": []any{hHost},
		}
	case "grpc":
		gs := map[string]any{}
		if sn := strings.TrimSpace(p["serviceName"]); sn != "" {
			gs["serviceName"] = sn
		}
		if strings.TrimSpace(p["mode"]) == "multi" {
			gs["multiMode"] = true
		}
		if auth := strings.TrimSpace(p["authority"]); auth != "" {
			gs["authority"] = auth
		}
		ss["grpcSettings"] = gs
	case "httpupgrade":
		ss["network"] = "httpupgrade"
		uh := strings.TrimSpace(p["host"])
		if uh == "" {
			uh = v.Host
		}
		up := strings.TrimSpace(p["path"])
		if up == "" {
			up = "/"
		}
		ss["httpupgradeSettings"] = map[string]any{"path": up, "host": uh}
	case "xhttp":
		ss["network"] = "xhttp"
		xh := strings.TrimSpace(p["host"])
		if xh == "" {
			xh = v.Host
		}
		xp := strings.TrimSpace(p["path"])
		if xp == "" {
			xp = "/"
		}
		xset := map[string]any{"path": xp, "host": xh}
		if mod := strings.TrimSpace(p["mode"]); mod != "" {
			xset["mode"] = mod
		}
		if ex := strings.TrimSpace(p["extra"]); ex != "" {
			var extra map[string]any
			if json.Unmarshal([]byte(ex), &extra) == nil {
				for k, val := range extra {
					if k == "host" || k == "path" || k == "mode" {
						continue
					}
					xset[k] = val
				}
			}
		}
		ss["xhttpSettings"] = xset
	}

	if pe := strings.TrimSpace(p["packetEncoding"]); pe != "" {
		ss["packetEncoding"] = pe
	}

	if s := strings.TrimSpace(bindIface); s != "" {
		ss["sockopt"] = map[string]any{"interface": s}
	}

	return out, nil
}

// testVlessViaXray: один процесс xray — GET test_urls через SOCKS; HTTP 2xx ⇒ конфиг рабочий.
func testVlessViaXray(ctx context.Context, xrayBin string, v *Vless, cfg *fileConfig, startupWait, testTimeout time.Duration, bindIface string) probeResult {
	logLevel := cfg.XrayLogLevel
	if xrayBin == "" {
		return probeResult{Why: "xray binary path empty"}
	}
	socksPort, err := reserveProbeSocksPort()
	if err != nil {
		return probeResult{Why: "listen free port: " + err.Error()}
	}

	xrayCfg, err := buildXrayConfig(v, socksPort, logLevel, bindIface)
	if err != nil {
		return probeResult{Why: "build xray json: " + err.Error()}
	}
	raw, err := json.Marshal(xrayCfg)
	if err != nil {
		return probeResult{Why: "marshal xray json: " + err.Error()}
	}
	tmpDir := probeTempDir(os.Getenv("MIR_TUNNEL_MODULE_DIR"))
	cfgPath := filepath.Join(tmpDir, fmt.Sprintf("xray_raw_%d.json", socksPort))
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		return probeResult{Why: "write temp xray config: " + err.Error()}
	}
	defer os.Remove(cfgPath)

	xrayLogPath := filepath.Join(tmpDir, fmt.Sprintf("xray_raw_%d.log", socksPort))
	lf, err := os.Create(xrayLogPath)
	if err != nil {
		return probeResult{Why: "create xray log: " + err.Error()}
	}
	defer func() {
		lf.Close()
		_ = os.Remove(xrayLogPath)
	}()

	cmd := exec.CommandContext(ctx, xrayBin, "run", "-c", cfgPath)
	cmd.Stdout = lf
	cmd.Stderr = lf
	if err := cmd.Start(); err != nil {
		return probeResult{Why: "xray start: " + err.Error()}
	}
	defer func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()

	if !waitProbeSocksListen(ctx, socksPort, time.Now().Add(startupWait)) {
		tail := readLogTail(xrayLogPath, 1200)
		if tail == "" {
			return probeResult{Why: "socks inbound not ready (xray exited or no listen); check xray binary and JSON"}
		}
		return probeResult{Why: "socks not ready, xray log tail: " + tail}
	}
	tr, err := socksHTTPTransport(socksPort)
	if err != nil {
		return probeResult{Why: "socks5 dialer: " + err.Error()}
	}
	fallbackIP := strings.TrimSpace(v.IP)
	if fallbackIP == "" {
		fallbackIP = resolveHost(v.Host)
	}
	return probeHTTPViaSocks(ctx, tr, cfg, testTimeout, "", fallbackIP)
}
