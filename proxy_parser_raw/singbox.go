package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
)

// subscriptionProxyFromSingbox returns socks5:// or http:// URL from the first
// socks / mixed / http inbound in a sing-box JSON config (same schema as mir-tunnel/config.json).
func subscriptionProxyFromSingbox(configPath string) (string, error) {
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return "", err
	}
	var root struct {
		Inbounds []json.RawMessage `json:"inbounds"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		return "", err
	}
	for _, block := range root.Inbounds {
		var m map[string]any
		if json.Unmarshal(block, &m) != nil {
			continue
		}
		typ, _ := m["type"].(string)
		typ = strings.ToLower(strings.TrimSpace(typ))
		switch typ {
		case "socks", "mixed":
			host := "127.0.0.1"
			if s, ok := m["listen"].(string); ok && strings.TrimSpace(s) != "" {
				host = strings.TrimSpace(s)
			}
			if host == "::" || host == "0.0.0.0" {
				host = "127.0.0.1"
			}
			port, ok := listenPort(m["listen_port"])
			if !ok {
				continue
			}
			return fmt.Sprintf("socks5://%s", net.JoinHostPort(host, strconv.Itoa(port))), nil
		case "http":
			host := "127.0.0.1"
			if s, ok := m["listen"].(string); ok && strings.TrimSpace(s) != "" {
				host = strings.TrimSpace(s)
			}
			if host == "::" || host == "0.0.0.0" {
				host = "127.0.0.1"
			}
			port, ok := listenPort(m["listen_port"])
			if !ok {
				continue
			}
			return "http://" + net.JoinHostPort(host, strconv.Itoa(port)), nil
		}
	}
	return "", fmt.Errorf("sing-box %s: no socks/mixed/http inbound with listen_port", configPath)
}

func listenPort(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		if x > 0 && x < 65536 {
			return int(x), true
		}
	case json.Number:
		n, err := strconv.Atoi(string(x))
		return n, err == nil && n > 0 && n < 65536
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(x))
		return n, err == nil && n > 0 && n < 65536
	}
	return 0, false
}

// resolveFetchProxySimple: -proxy > singbox JSON path > SUB_FETCH_PROXY.
func resolveFetchProxySimple(flagProxy, singboxPath string) (string, error) {
	if s := strings.TrimSpace(flagProxy); s != "" {
		return s, nil
	}
	if strings.TrimSpace(singboxPath) != "" {
		return subscriptionProxyFromSingbox(singboxPath)
	}
	return strings.TrimSpace(os.Getenv("SUB_FETCH_PROXY")), nil
}
