package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// probeTempDir: os.TempDir() в Magisk Action часто /dev/tmp (нет каталога) → мгновенный FAIL всех probe.
func probeTempDir(moduleDir string) string {
	if d := strings.TrimSpace(os.Getenv("MIR_TUNNEL_PROBE_TMPDIR")); d != "" {
		_ = os.MkdirAll(d, 0o700)
		return d
	}
	if d := strings.TrimSpace(os.Getenv("TMPDIR")); d != "" {
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			return d
		}
	}
	for _, d := range []string{
		"/data/local/tmp",
		filepath.Join(strings.TrimSpace(moduleDir), ".probe_tmp"),
	} {
		if d == "" {
			continue
		}
		if err := os.MkdirAll(d, 0o700); err == nil {
			return d
		}
	}
	if runtime.GOOS == "android" || runtime.GOOS == "linux" {
		if err := os.MkdirAll("/data/local/tmp", 0o755); err == nil {
			return "/data/local/tmp"
		}
	}
	return os.TempDir()
}
