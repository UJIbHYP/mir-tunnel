package main

import (
	"encoding/json"
	"testing"
)

func TestSplitEnabledModes(t *testing.T) {
	got := splitEnabledModes("sub, conf_file")
	if len(got) != 2 || got[0] != "sub" || got[1] != "conf_file" {
		t.Fatalf("%v", got)
	}
}

func TestFlexStringListUnmarshal(t *testing.T) {
	var f flexStringList
	if err := json.Unmarshal([]byte(`"sub, conf_file"`), &f); err != nil {
		t.Fatal(err)
	}
	if len(f) != 2 {
		t.Fatalf("%v", f)
	}
}

func TestResolveEnabledModesDefault(t *testing.T) {
	c := fileConfig{}
	c.defaults()
	if !c.outputModeSub() || !c.outputModeConfFile() {
		t.Fatalf("default both: sub=%v conf=%v", c.outputModeSub(), c.outputModeConfFile())
	}
}

func TestResolveEnabledModesSubOnly(t *testing.T) {
	c := fileConfig{EnabledModes: flexStringList{"sub"}}
	c.resolveEnabledModes()
	if !c.outputModeSub() || c.outputModeConfFile() {
		t.Fatalf("sub only: sub=%v conf=%v", c.outputModeSub(), c.outputModeConfFile())
	}
}

func TestRefreshUpdateSubConfFileOnlyUpdatesStats(t *testing.T) {
	cfg := fileConfig{EnabledModes: flexStringList{"conf_file"}}
	cfg.resolveEnabledModes()
	st := &appState{}
	refreshUpdateSub(st, &cfg, []string{"vless://x"}, "", 42, 10, 3)
	sh := st.snapshot()
	if sh.LastRawVless != 42 || sh.LastCandidates != 10 || sh.LastPassedProbe != 3 {
		t.Fatalf("stats: raw=%d cand=%d passed=%d", sh.LastRawVless, sh.LastCandidates, sh.LastPassedProbe)
	}
	if len(sh.Lines) != 0 {
		t.Fatalf("conf_file-only must not store /sub lines, got %d", len(sh.Lines))
	}
}
