package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestVlessToSingboxOutboundReality(t *testing.T) {
	ln := "vless://11111111-1111-4111-8111-111111111111@example.com:443?encryption=none&flow=xtls-rprx-vision&security=reality&sni=www.example.com&fp=chrome&pbk=AbCdEfGhIjKlMnOpQrStUvWxYz0123456789012345678&sid=0123456789abcdef&type=tcp&headerType=none#RU_test"
	v := parseVless(ln)
	if v == nil {
		t.Fatal("parseVless")
	}
	m, err := vlessToSingboxOutbound(v, "n1")
	if err != nil {
		t.Fatal(err)
	}
	if m["type"] != "vless" || m["tag"] != "n1" {
		t.Fatalf("type/tag: %#v", m)
	}
	tls, _ := m["tls"].(map[string]any)
	if tls == nil || tls["enabled"] != true {
		t.Fatalf("tls: %#v", tls)
	}
	r, _ := tls["reality"].(map[string]any)
	if r == nil || r["public_key"] == "" {
		t.Fatalf("reality: %#v", r)
	}
}

func TestMergeBoxSingboxJSONKeepsRoute(t *testing.T) {
	tpl := []byte(`{"outbounds":[{"type":"selector","tag":"GLOBAL","outbounds":["direct"],"default":"direct"},{"type":"direct","tag":"direct"}],"route":{"final":"GLOBAL"}}`)
	ln := "vless://11111111-1111-4111-8111-111111111111@example.com:443?encryption=none&security=reality&sni=www.example.com&pbk=AbCdEfGhIjKlMnOpQrStUvWxYz0123456789012345678&sid=a1&type=tcp&headerType=none"
	out, err := mergeBoxSingboxJSON(tpl, []string{ln}, boxSelectorPreserve{})
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(out, &root); err != nil {
		t.Fatal(err)
	}
	if root["route"] == nil {
		t.Fatal("route stripped")
	}
	obs, _ := root["outbounds"].([]any)
	if len(obs) < 3 {
		t.Fatalf("outbounds len=%d", len(obs))
	}
	sel, _ := obs[0].(map[string]any)
	tags, _ := sel["outbounds"].([]any)
	if len(tags) < 2 || !strings.Contains(jsonStr(tags), "direct") {
		t.Fatalf("selector outbounds: %#v", tags)
	}
}

func jsonStr(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
