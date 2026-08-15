package main

import (
	"log"
	"os"
	"path/filepath"
	"strings"
)

const parserSubscriptionsFileName = "parser_subscriptions.json"

const boxConfigTemplateBaseName = "box_config_template.json"

func applyDefaultBoxSingboxIfTemplatePresent(moduleDir string, cfg *fileConfig) {
	if strings.TrimSpace(os.Getenv("MIR_TUNNEL_BOX_SINGBOX_DISABLE")) == "1" {
		return
	}
	if strings.TrimSpace(moduleDir) == "" {
		return
	}
	if strings.TrimSpace(cfg.BoxSingboxTemplate) != "" {
		return
	}
	p := filepath.Join(moduleDir, boxConfigTemplateBaseName)
	fi, err := os.Stat(p)
	if err != nil || fi.IsDir() {
		return
	}
	cfg.BoxSingboxTemplate = boxConfigTemplateBaseName
	if strings.TrimSpace(cfg.BoxSingboxOutput) == "" {
		cfg.BoxSingboxOutput = "/data/adb/box/sing-box/config.json"
	}
	log.Printf("mir-tunnel: box sing-box: авто — шаблон %s → %s (отключить: удалите файл или MIR_TUNNEL_BOX_SINGBOX_DISABLE=1)", cfg.BoxSingboxTemplate, cfg.BoxSingboxOutput)
}

const DefaultModuleDir = "."

var defaultTestURLs = []string{
	"https://ipinfo.io/json",
}
