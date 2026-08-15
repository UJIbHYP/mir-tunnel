package main

import (
	"testing"
)

func TestParseProxyURIHysteria2(t *testing.T) {
	ln := "hy2://u5603138587:yZAwqo1XRlbeNtTJuiJy9bXy@95.164.123.110:8443?sni=95.164.123.110#DE_test"
	v := parseProxyURI(ln)
	if v == nil {
		t.Fatal("parseProxyURI hy2")
	}
	if v.Scheme != schemeHysteria2 {
		t.Fatalf("scheme=%q", v.Scheme)
	}
	if v.UUID != "u5603138587:yZAwqo1XRlbeNtTJuiJy9bXy" {
		t.Fatalf("password=%q", v.UUID)
	}
	if v.Host != "95.164.123.110" || v.Port != "8443" {
		t.Fatalf("host/port=%s:%s", v.Host, v.Port)
	}
	p := parseQuery(v.Params)
	if p["sni"] != "95.164.123.110" {
		t.Fatalf("sni=%q", p["sni"])
	}
}

func TestParseProxyURITrojan(t *testing.T) {
	ln := "trojan://8r%3C%5B9'l6hAO%238ZQi@193.222.62.67:8443?security=tls&sni=Koma-YT.PAGeS.Dev&type=ws&path=/tr&host=Koma-YT.PAGeS.Dev#test"
	v := parseProxyURI(ln)
	if v == nil {
		t.Fatal("parseProxyURI trojan")
	}
	if v.Scheme != schemeTrojan {
		t.Fatalf("scheme=%q", v.Scheme)
	}
	if v.Host != "193.222.62.67" || v.Port != "8443" {
		t.Fatalf("host/port=%s:%s", v.Host, v.Port)
	}
	if v.UUID == "" {
		t.Fatal("empty password")
	}
}

func TestHysteria2ToSingboxOutbound(t *testing.T) {
	ln := "hy2://user:pass@example.com:443?sni=example.com#n"
	v := parseProxyURI(ln)
	if v == nil {
		t.Fatal("parse")
	}
	m, err := hysteria2ToSingboxOutbound(v, "h1")
	if err != nil {
		t.Fatal(err)
	}
	if m["type"] != "hysteria2" || m["password"] != "user:pass" {
		t.Fatalf("%v", m)
	}
	tls, _ := m["tls"].(map[string]any)
	if tls["server_name"] != "example.com" {
		t.Fatalf("tls sni=%v", tls["server_name"])
	}
}

func TestTrojanToSingboxOutboundWS(t *testing.T) {
	ln := "trojan://sekret@example.com:443?security=tls&sni=example.com&type=ws&path=/p&host=example.com#n"
	v := parseProxyURI(ln)
	if v == nil {
		t.Fatal("parse")
	}
	m, err := trojanToSingboxOutbound(v, "t1")
	if err != nil {
		t.Fatal(err)
	}
	if m["type"] != "trojan" {
		t.Fatalf("type=%v", m["type"])
	}
	if _, ok := m["transport"]; !ok {
		t.Fatal("expected ws transport")
	}
}

func TestExtractProxyLinesMixed(t *testing.T) {
	body := []byte("vless://u@1.2.3.4:443?encryption=none#x\nhy2://a:b@5.6.7.8:8443#y\ntrojan://p@9.9.9.9:443#z\nvmess://x\n")
	lines := extractProxyLines(body)
	if len(lines) != 3 {
		t.Fatalf("got %d lines: %v", len(lines), lines)
	}
}
