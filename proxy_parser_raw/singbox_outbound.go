package main

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

func applySingboxDialToggles(out map[string]any) {
	out["tcp_fast_open"] = true
	out["tcp_multi_path"] = true
	out["udp_fragment"] = true
}

// proxyToSingboxOutbound: vless / hysteria2 / trojan URI → sing-box outbound.
func proxyToSingboxOutbound(v *Vless, tag string) (map[string]any, error) {
	switch strings.TrimSpace(v.Scheme) {
	case "", schemeVless:
		return vlessToSingboxOutbound(v, tag)
	case schemeHysteria2:
		return hysteria2ToSingboxOutbound(v, tag)
	case schemeTrojan:
		return trojanToSingboxOutbound(v, tag)
	default:
		return nil, fmt.Errorf("unsupported scheme %q", v.Scheme)
	}
}

func hysteria2ToSingboxOutbound(v *Vless, tag string) (map[string]any, error) {
	port, err := strconv.Atoi(strings.TrimSpace(v.Port))
	if err != nil || port <= 0 || port >= 65536 {
		return nil, fmt.Errorf("bad port %q", v.Port)
	}
	p := parseQuery(v.Params)
	serverHost := strings.TrimSpace(v.Host)
	if ip := strings.TrimSpace(v.IP); ip != "" && net.ParseIP(ip) != nil {
		serverHost = ip
	}
	out := map[string]any{
		"type":        "hysteria2",
		"tag":         tag,
		"server":      serverHost,
		"server_port": port,
		"password":    strings.TrimSpace(v.UUID),
	}
	applySingboxDialToggles(out)
	up := strings.TrimSpace(p["upmbps"])
	if up == "" {
		up = strings.TrimSpace(p["up_mbps"])
	}
	if up != "" {
		if n, err := strconv.Atoi(up); err == nil && n > 0 {
			out["up_mbps"] = n
		}
	}
	down := strings.TrimSpace(p["downmbps"])
	if down == "" {
		down = strings.TrimSpace(p["down_mbps"])
	}
	if down != "" {
		if n, err := strconv.Atoi(down); err == nil && n > 0 {
			out["down_mbps"] = n
		}
	}
	obfsPass := strings.TrimSpace(p["obfs-password"])
	if obfsPass == "" {
		obfsPass = strings.TrimSpace(p["obfsPassword"])
	}
	obfsType := strings.TrimSpace(p["obfs"])
	if obfsPass != "" {
		if obfsType == "" {
			obfsType = "salamander"
		}
		out["obfs"] = map[string]any{
			"type":     obfsType,
			"password": obfsPass,
		}
	}
	tls, err := singboxTLSFromQuery(p, v.Host, true)
	if err != nil {
		return nil, err
	}
	out["tls"] = tls
	return out, nil
}

func trojanToSingboxOutbound(v *Vless, tag string) (map[string]any, error) {
	port, err := strconv.Atoi(strings.TrimSpace(v.Port))
	if err != nil || port <= 0 || port >= 65536 {
		return nil, fmt.Errorf("bad port %q", v.Port)
	}
	p := parseQuery(v.Params)
	security := strings.ToLower(strings.TrimSpace(p["security"]))
	if security == "" {
		security = "tls"
	}
	network := strings.ToLower(strings.TrimSpace(p["type"]))
	if network == "" {
		network = "tcp"
	}
	serverHost := strings.TrimSpace(v.Host)
	if ip := strings.TrimSpace(v.IP); ip != "" && net.ParseIP(ip) != nil {
		serverHost = ip
	}
	out := map[string]any{
		"type":        "trojan",
		"tag":         tag,
		"server":      serverHost,
		"server_port": port,
		"password":    strings.TrimSpace(v.UUID),
	}
	applySingboxDialToggles(out)
	if security == "tls" || security == "reality" {
		tls, err := singboxTLSFromQuery(p, v.Host, security == "reality")
		if err != nil {
			return nil, err
		}
		out["tls"] = tls
	}
	tport, err := vlessSingboxTransport(network, p, v)
	if err != nil {
		return nil, err
	}
	if tport != nil {
		out["transport"] = tport
	}
	return out, nil
}

// singboxTLSFromQuery: TLS для trojan/hysteria2 (reality=false для hy2 по умолчанию).
func singboxTLSFromQuery(p map[string]string, host string, allowReality bool) (map[string]any, error) {
	security := strings.ToLower(strings.TrimSpace(p["security"]))
	if security == "" {
		security = "tls"
	}
	tls := map[string]any{"enabled": true}
	sni := strings.TrimSpace(p["sni"])
	if sni == "" {
		sni = host
	}
	tls["server_name"] = sni
	if fp := strings.TrimSpace(p["fp"]); fp != "" {
		tls["utls"] = map[string]any{"enabled": true, "fingerprint": fp}
	}
	if alpn := strings.TrimSpace(p["alpn"]); alpn != "" {
		var al []any
		for _, a := range strings.Split(alpn, ",") {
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
	if allow == "" {
		allow = strings.ToLower(strings.TrimSpace(p["insecure"]))
	}
	if allow == "1" || allow == "true" || allow == "yes" {
		tls["insecure"] = true
	}
	if allowReality && security == "reality" {
		pbk := strings.TrimSpace(p["pbk"])
		if pbk == "" {
			return nil, fmt.Errorf("reality without pbk")
		}
		tls["reality"] = map[string]any{
			"enabled":    true,
			"public_key": pbk,
			"short_id":   strings.TrimSpace(p["sid"]),
		}
		if _, ok := tls["utls"]; !ok {
			tls["utls"] = map[string]any{"enabled": true, "fingerprint": "chrome"}
		}
	}
	return tls, nil
}
