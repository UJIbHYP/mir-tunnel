package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBuildProbeSingboxRoot_NoClashAPI_DynamicSocks(t *testing.T) {
	v := &Vless{
		UUID:   "00000000-0000-0000-0000-000000000001",
		Host:   "example.com",
		Port:   "443",
		Params: "security=reality&pbk=abc&sni=example.com&fp=chrome",
	}
	root, err := buildProbeSingboxRoot(v, 45123, "wlan0", "error")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(root)
	s := string(raw)
	if strings.Contains(s, "clash_api") || strings.Contains(s, "9090") {
		t.Fatalf("probe config must not include clash API: %s", s)
	}
	if strings.Contains(s, `"sniff"`) {
		t.Fatal("probe config must not use legacy sniff inbound field (sing-box 1.13+)")
	}
	inb := root["inbounds"].([]any)[0].(map[string]any)
	if inb["listen_port"].(int) != 45123 {
		t.Fatalf("listen_port: %v", inb["listen_port"])
	}
	dns := root["dns"].(map[string]any)
	if dns["final"] != "probe-dns" {
		t.Fatalf("dns.final: %v", dns["final"])
	}
	rt := root["route"].(map[string]any)
	if rt["default_domain_resolver"] != "probe-dns" {
		t.Fatalf("route.default_domain_resolver: %v", rt["default_domain_resolver"])
	}
}

func TestBuildProbeSingboxRoot_IPNoDNSBlock(t *testing.T) {
	v := &Vless{
		UUID: "00000000-0000-0000-0000-000000000001",
		Host: "1.2.3.4",
		IP:   "1.2.3.4",
		Port: "443",
	}
	root, err := buildProbeSingboxRoot(v, 45124, "", "error")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := root["dns"]; ok {
		t.Fatal("expected no dns block when server is IP")
	}
}

func TestNormalizeProbeEngineSingBoxHyphen(t *testing.T) {
	for _, in := range []string{"sing-box", "singbox", "Sing-Box", " SING-BOX "} {
		if normalizeProbeEngine(in) != "singbox" {
			t.Fatalf("normalizeProbeEngine(%q) = %q", in, normalizeProbeEngine(in))
		}
		cfg := &fileConfig{ProbeEngine: in}
		if !probeUsesSingbox(cfg) {
			t.Fatalf("probeUsesSingbox must accept JSON value %q", in)
		}
	}
	cfg := &fileConfig{ProbeEngine: "sing-box"}
	applyProbeEngineForRefresh(cfg, "", "")
	if cfg.ProbeEngine != "singbox" || !probeUsesSingbox(cfg) {
		t.Fatalf("after apply: ProbeEngine=%q", cfg.ProbeEngine)
	}
}

func TestCapProbeWorkersForEngine(t *testing.T) {
	t.Setenv("MIR_TUNNEL_PROBE_SINGBOX_MAX_PARALLEL", "")
	cfg := &fileConfig{ProbeEngine: "singbox", MaxWorkers: 32}
	if got := capProbeWorkersForEngine(cfg, 32); got != 32 {
		t.Fatalf("singbox workers from max_workers: got %d want 32", got)
	}
	cfg.ProbeSingboxMaxParallel = 6
	if got := capProbeWorkersForEngine(cfg, 32); got != 6 {
		t.Fatalf("singbox workers from probe_singbox_max_parallel: got %d want 6", got)
	}
	cfg.ProbeEngine = "xray"
	if got := capProbeWorkersForEngine(cfg, 32); got != 32 {
		t.Fatalf("xray workers: got %d", got)
	}
}

func TestProbeSingboxMaxParallelPriority(t *testing.T) {
	t.Setenv("MIR_TUNNEL_PROBE_SINGBOX_MAX_PARALLEL", "")
	cfg := &fileConfig{MaxWorkers: 16, ProbeSingboxMaxParallel: 8}
	if got := probeSingboxMaxParallel(cfg); got != 8 {
		t.Fatalf("json field: got %d", got)
	}
	cfg.ProbeSingboxMaxParallel = 0
	if got := probeSingboxMaxParallel(cfg); got != 16 {
		t.Fatalf("fallback max_workers: got %d", got)
	}
}
