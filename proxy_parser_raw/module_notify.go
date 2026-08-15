package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const notifyTextMax = 200

func sanitizeNotifyText(s string) string {
	s = strings.ReplaceAll(s, "\x00", "")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	if len(s) > notifyTextMax {
		s = s[:notifyTextMax-3] + "..."
	}
	return strings.TrimSpace(s)
}

// runModuleNotifyUser вызывает notify_user из mir_tunnel_lib.sh (уведомление в шторке)
// и обновляет description в module.prop (прогресс в Magisk Manager).
func runModuleNotifyUser(moduleDir, msg string) {
	msg = sanitizeNotifyText(msg)
	if moduleDir == "" || msg == "" {
		return
	}
	lib := filepath.Join(moduleDir, "mir_tunnel_lib.sh")
	if st, err := os.Stat(lib); err != nil || st.IsDir() {
		return
	}
	sh := "/bin/sh"
	if _, err := os.Stat(sh); err != nil {
		sh = "/system/bin/sh"
	}
	if _, err := os.Stat(sh); err != nil {
		sh = "sh"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sh, "-c", `export MODULE_PATH="$MODULE_PATH"; . "$_LIB" && notify_user "$NOTIFY_TEXT" && mir_tunnel_set_state "$STATE_TEXT"`)
	// Truncate state for module.prop description (keep it short)
	stateText := msg
	if len(stateText) > 60 {
		stateText = stateText[:57] + "..."
	}
	cmd.Env = append(os.Environ(),
		"MODULE_PATH="+moduleDir,
		"_LIB="+lib,
		"NOTIFY_TEXT="+msg,
		"STATE_TEXT="+stateText,
	)
	cmd.Stdout = nil
	cmd.Stderr = nil
	_ = cmd.Run()
}
