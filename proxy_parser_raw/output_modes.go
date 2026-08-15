package main

import (
	"encoding/json"
	"log"
	"os"
	"strings"
)

const (
	outputModeSub      = "sub"
	outputModeConfFile = "conf_file"
)

// flexStringList: JSON-массив ["sub","conf_file"] или строка "sub, conf_file".
type flexStringList []string

func (f *flexStringList) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" {
		*f = nil
		return nil
	}
	if strings.HasPrefix(s, `"`) {
		var one string
		if err := json.Unmarshal(b, &one); err != nil {
			return err
		}
		*f = splitEnabledModes(one)
		return nil
	}
	var arr []string
	if err := json.Unmarshal(b, &arr); err != nil {
		return err
	}
	*f = arr
	return nil
}

func splitEnabledModes(s string) []string {
	s = strings.ReplaceAll(s, "#", " ")
	s = strings.ReplaceAll(s, "\n", ",")
	var out []string
	for _, part := range strings.Split(s, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		// «enabled modes sub conf_file» в одной строке
		for _, w := range strings.Fields(p) {
			w = strings.TrimSpace(w)
			if w == "" || strings.EqualFold(w, "enabled") || strings.EqualFold(w, "modes") || strings.EqualFold(w, "mode") {
				continue
			}
			out = append(out, w)
		}
	}
	return out
}

func (c *fileConfig) resolveEnabledModes() {
	c.modeSub = false
	c.modeConfFile = false
	modes := c.EnabledModes
	if s := strings.TrimSpace(os.Getenv("MIR_TUNNEL_ENABLED_MODES")); s != "" {
		modes = splitEnabledModes(s)
	}
	if len(modes) == 0 {
		c.modeSub = true
		c.modeConfFile = true
		return
	}
	for _, m := range modes {
		switch strings.ToLower(strings.TrimSpace(m)) {
		case outputModeSub:
			c.modeSub = true
		case outputModeConfFile, "conffile", "conf", "config_file", "config":
			c.modeConfFile = true
		default:
			log.Printf("mir-tunnel: enabled_modes: неизвестный режим %q (ожидаются sub, conf_file)", m)
		}
	}
}

func (c *fileConfig) outputModeSub() bool {
	return c.modeSub
}

func (c *fileConfig) outputModeConfFile() bool {
	return c.modeConfFile
}

func refreshUpdateSub(st *appState, cfg *fileConfig, lines []string, err string, raw, cand, passed int) {
	if cfg.outputModeSub() {
		st.set(lines, err, raw, cand, passed)
		return
	}
	// conf_file без sub: /sub не ведём, но счётчики нужны для exit -once (иначе всегда exit 1 → ложный VK).
	if cfg.outputModeConfFile() {
		st.setStats(err, raw, cand, passed)
	}
}

func bool01(b bool) int {
	if b {
		return 1
	}
	return 0
}

func enabledModesLabel(c *fileConfig) string {
	var parts []string
	if c.outputModeSub() {
		parts = append(parts, outputModeSub)
	}
	if c.outputModeConfFile() {
		parts = append(parts, outputModeConfFile)
	}
	return strings.Join(parts, ",")
}

func (c *fileConfig) applyOutputModeSideEffects(moduleDir string) {
	if !c.outputModeConfFile() {
		c.BoxSingboxTemplate = ""
		c.BoxSingboxOutput = ""
		c.BoxSingboxServiceScript = ""
	}
	if !c.outputModeSub() {
		c.LocalSubscriptionURL = ""
	}
	if c.outputModeConfFile() {
		applyDefaultBoxSingboxIfTemplatePresent(moduleDir, c)
	}
}
