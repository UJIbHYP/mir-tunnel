//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestBuildXrayRealityJSONAcceptedByXray(t *testing.T) {
	xrayBin := "xray"
	if p, err := exec.LookPath(xrayBin); err != nil {
		t.Skip("xray not in PATH")
	} else {
		xrayBin = p
	}
	v := parseVless("vless://00000000-0000-0000-0000-000000000001@127.0.0.1:443?encryption=none&security=reality&pbk=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA&sid=0000&fp=chrome&type=tcp&sni=www.microsoft.com#t")
	if v == nil {
		t.Fatal("parse vless")
	}
	m, err := buildXrayConfig(v, 19999, "warning", "")
	if err != nil {
		t.Fatal(err)
	}
	rs := m["outbounds"].([]any)[0].(map[string]any)["streamSettings"].(map[string]any)["realitySettings"].(map[string]any)
	if rs["password"] == nil {
		t.Fatal("expected realitySettings.password for Xray 26+")
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	out, _ := exec.Command("timeout", "1s", xrayBin, "run", "-c", cfgPath).CombinedOutput()
	if bytes.Contains(out, []byte("Failed to start")) {
		t.Fatalf("xray rejected config: %s", out)
	}
}
