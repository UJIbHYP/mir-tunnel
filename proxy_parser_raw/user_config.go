package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

func defaultLogFileForPlatform(moduleDir string) string {
	if runtime.GOOS == "linux" {
		return ""
	}
	return filepath.Join(moduleDir, "proxy_parser_raw.log")
}

func parseSubnetCSV(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", ",")
	var out []string
	for _, part := range strings.Split(s, ",") {
		p := strings.TrimSpace(part)
		if p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func applyTargetSubnetsFromEnv(cfg *fileConfig) {
	if got := parseSubnetCSV(os.Getenv("MIR_TUNNEL_TARGET_SUBNETS")); len(got) > 0 {
		cfg.TargetSubnets = got
	}
}

func applyCIDRWhitelistPathFromEnv(cfg *fileConfig) {
	if s := strings.TrimSpace(os.Getenv("MIR_TUNNEL_CIDR_WHITELIST")); s != "" {
		cfg.CIDRWhitelistPath = s
	}
}

func applyTopOutFromEnv(cfg *fileConfig) {
	s := strings.TrimSpace(os.Getenv("MIR_TUNNEL_TOP_OUT"))
	if s == "" {
		return
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return
	}
	cfg.TopOut = n
}

func normSubscriptionURL(u string) string {
	u = strings.TrimSpace(strings.ToLower(u))
	u = strings.TrimSuffix(u, "/")
	return u
}

func applyLocalSubscriptionURLFromEnv(cfg *fileConfig) {
	if s := strings.TrimSpace(os.Getenv("MIR_TUNNEL_LOCAL_SUBSCRIPTION_URL")); s != "" {
		cfg.LocalSubscriptionURL = s
	}
}

func mergeLocalSubscriptionFirst(cfg *fileConfig) {
	loc := strings.TrimSpace(cfg.LocalSubscriptionURL)
	if loc == "" {
		return
	}
	nloc := normSubscriptionURL(loc)
	out := []string{loc}
	seen := map[string]struct{}{nloc: {}}
	for _, u := range cfg.SubscriptionURLs {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		nu := normSubscriptionURL(u)
		if _, ok := seen[nu]; ok {
			continue
		}
		seen[nu] = struct{}{}
		out = append(out, u)
	}
	cfg.SubscriptionURLs = out
}

// loadUserConfig: единый parser_subscriptions.json (парсер + shell через -export-shell).
func loadUserConfig(moduleDir string) fileConfig {
	cfg := defaultRuntimeConfig(moduleDir)
	path := filepath.Join(moduleDir, parserSubscriptionsFileName)
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg
	}
	var doc fileConfig
	if err := json.Unmarshal(raw, &doc); err != nil {
		log.Printf("mir-tunnel: %s: невалидный JSON, встроенные дефолты: %v", path, err)
		return cfg
	}
	mergeUserConfig(&cfg, &doc)
	if doc.SubscriptionURLs != nil {
		cfg.SubscriptionURLs = append([]string(nil), doc.SubscriptionURLs...)
		log.Printf("mir-tunnel: подписки из %s (%d URL)", path, len(cfg.SubscriptionURLs))
	} else {
		cfg.SubscriptionURLs = resolveSubscriptionURLs(moduleDir, nil)
		log.Printf("mir-tunnel: подписки из shared/embedded (%d URL)", len(cfg.SubscriptionURLs))
	}
	applyTargetSubnetsFromEnv(&cfg)
	applyCIDRWhitelistPathFromEnv(&cfg)
	applyTopOutFromEnv(&cfg)
	applyLocalSubscriptionURLFromEnv(&cfg)
	mergeLocalSubscriptionFirst(&cfg)
	return cfg
}

func mergeUserConfig(dst, src *fileConfig) {
	if src.TargetSubnets != nil && strings.TrimSpace(os.Getenv("MIR_TUNNEL_TARGET_SUBNETS")) == "" {
		dst.TargetSubnets = append([]string(nil), src.TargetSubnets...)
	}
	if src.CIDRWhitelistPath != "" && strings.TrimSpace(os.Getenv("MIR_TUNNEL_CIDR_WHITELIST")) == "" {
		dst.CIDRWhitelistPath = strings.TrimSpace(src.CIDRWhitelistPath)
	}
	if src.LocalSubscriptionURL != "" {
		dst.LocalSubscriptionURL = strings.TrimSpace(src.LocalSubscriptionURL)
	}
	dst.SkipExitCountryRename = src.SkipExitCountryRename
	dst.SkipGeoIPLookup = src.SkipGeoIPLookup
	if src.XrayStartupWaitSec > 0 {
		dst.XrayStartupWaitSec = src.XrayStartupWaitSec
	}
	if src.XrayTestTimeoutSec > 0 {
		dst.XrayTestTimeoutSec = src.XrayTestTimeoutSec
	}
	if src.MaxWorkers > 0 {
		dst.MaxWorkers = src.MaxWorkers
	}
	if src.ProbeSingboxMaxParallel > 0 {
		dst.ProbeSingboxMaxParallel = src.ProbeSingboxMaxParallel
	}
	if src.RefreshIntervalSec > 0 {
		dst.RefreshIntervalSec = src.RefreshIntervalSec
	}
	if src.TopOut > 0 && strings.TrimSpace(os.Getenv("MIR_TUNNEL_TOP_OUT")) == "" {
		dst.TopOut = src.TopOut
	}
	if src.RussiaExitMax != 0 || src.RussiaExitMax < 0 {
		dst.RussiaExitMax = src.RussiaExitMax
	}
	if src.Debug {
		dst.Debug = true
	}
	if strings.TrimSpace(src.LogFile) != "" {
		dst.LogFile = strings.TrimSpace(src.LogFile)
	}
	if strings.TrimSpace(src.BoxSingboxTemplate) != "" {
		dst.BoxSingboxTemplate = strings.TrimSpace(src.BoxSingboxTemplate)
	}
	if strings.TrimSpace(src.BoxSingboxOutput) != "" {
		dst.BoxSingboxOutput = strings.TrimSpace(src.BoxSingboxOutput)
	}
	if src.BoxSingboxRestart != nil {
		dst.BoxSingboxRestart = src.BoxSingboxRestart
	}
	if strings.TrimSpace(src.BoxSingboxServiceScript) != "" {
		dst.BoxSingboxServiceScript = strings.TrimSpace(src.BoxSingboxServiceScript)
	}
	if strings.TrimSpace(src.ProbeEngine) != "" {
		dst.ProbeEngine = strings.TrimSpace(src.ProbeEngine)
	}
	dst.BatchProbeEnable = src.BatchProbeEnable
	if src.BatchProbeSize > 0 {
		dst.BatchProbeSize = src.BatchProbeSize
	}
	if src.BatchProbeTimeoutMS > 0 {
		dst.BatchProbeTimeoutMS = src.BatchProbeTimeoutMS
	}
	dst.SubscriptionUseTextproxy = src.SubscriptionUseTextproxy
	if strings.TrimSpace(src.SubscriptionTextproxyLang) != "" {
		dst.SubscriptionTextproxyLang = strings.TrimSpace(src.SubscriptionTextproxyLang)
	}
	mergeModuleSettings(dst, src)
}

func mergeModuleSettings(dst, src *fileConfig) {
	if s := strings.TrimSpace(src.Peer); s != "" {
		dst.Peer = s
	}
	if s := strings.TrimSpace(src.VKLink); s != "" {
		dst.VKLink = s
	}
	if s := strings.TrimSpace(src.Listen); s != "" {
		dst.Listen = s
	}
	if src.VKTunnelCaptchaWaitSec >= 0 {
		dst.VKTunnelCaptchaWaitSec = src.VKTunnelCaptchaWaitSec
	}
	if src.VlessThreads > 0 {
		dst.VlessThreads = src.VlessThreads
	}
	if s := strings.TrimSpace(src.ParserListen); s != "" {
		dst.ParserListen = s
	}
	if s := strings.TrimSpace(src.ParserRefreshURL); s != "" {
		dst.ParserRefreshURL = s
	}
	if s := strings.TrimSpace(src.SocksHost); s != "" {
		dst.SocksHost = s
	}
	if src.SocksPort > 0 {
		dst.SocksPort = src.SocksPort
	}
	if src.SocksWaitSec > 0 {
		dst.SocksWaitSec = src.SocksWaitSec
	}
	if src.SocksHTTPWarmupSec >= 0 {
		dst.SocksHTTPWarmupSec = src.SocksHTTPWarmupSec
	}
	if s := strings.TrimSpace(src.SocksProbeURL); s != "" {
		dst.SocksProbeURL = s
	}
	if src.SocksProbeMaxSec > 0 {
		dst.SocksProbeMaxSec = src.SocksProbeMaxSec
	}
	if src.VKStartRetryMax > 0 {
		dst.VKStartRetryMax = src.VKStartRetryMax
	}
	if src.VKStartRetrySleepSec > 0 {
		dst.VKStartRetrySleepSec = src.VKStartRetrySleepSec
	}
	if src.SocksVKRestartMax >= 0 {
		dst.SocksVKRestartMax = src.SocksVKRestartMax
	}
	if src.SocksFailRestartSing >= 0 {
		dst.SocksFailRestartSing = src.SocksFailRestartSing
	}
	if src.BootInitialRefresh >= 0 {
		dst.BootInitialRefresh = src.BootInitialRefresh
	}
	if src.BootInitialRefreshDelaySec > 0 {
		dst.BootInitialRefreshDelaySec = src.BootInitialRefreshDelaySec
	}
	if src.BootStartVK >= 0 {
		dst.BootStartVK = src.BootStartVK
	}
	if src.ActionMenuVolSec > 0 {
		dst.ActionMenuVolSec = src.ActionMenuVolSec
	}
	if s := strings.TrimSpace(src.WifiPrefix); s != "" {
		dst.WifiPrefix = s
	}
	if src.NotifyEnable >= 0 {
		dst.NotifyEnable = src.NotifyEnable
	}
	if src.BalanceEnable >= 0 {
		dst.BalanceEnable = src.BalanceEnable
	}
	if src.BalanceIntervalSec > 0 {
		dst.BalanceIntervalSec = src.BalanceIntervalSec
	}
	if s := strings.TrimSpace(src.ClashAPIAddr); s != "" {
		dst.ClashAPIAddr = s
	}
	if s := strings.TrimSpace(src.ClashAPISecret); s != "" {
		dst.ClashAPISecret = s
	}
	if s := strings.TrimSpace(src.BalanceGroup); s != "" {
		dst.BalanceGroup = s
	}
	if s := strings.TrimSpace(src.BalanceProbeURL); s != "" {
		dst.BalanceProbeURL = s
	}
	if src.BalanceProbeTimeoutMS > 0 {
		dst.BalanceProbeTimeoutMS = src.BalanceProbeTimeoutMS
	}
	if len(src.EnabledModes) > 0 && strings.TrimSpace(os.Getenv("MIR_TUNNEL_ENABLED_MODES")) == "" {
		dst.EnabledModes = append(flexStringList(nil), src.EnabledModes...)
	}
}

func defaultRuntimeConfig(moduleDir string) fileConfig {
	sharedTestURLs := resolveSharedTestURLs(moduleDir)
	testURLs := defaultTestURLs
	if len(sharedTestURLs) > 0 {
		testURLs = sharedTestURLs
	}
	return fileConfig{
		TestURLs:                  append([]string(nil), testURLs...),
		SubscriptionURLs:          append([]string(nil), resolveSubscriptionURLs(moduleDir, nil)...),
		Base64Encode:              true,
		XrayStartupWaitSec:        0,
		XrayTestTimeoutSec:        0,
		MaxWorkers:                16,
		ProbeSingboxMaxParallel:   0,
		RefreshIntervalSec:        0,
		XrayLogLevel:              "warning",
		SingboxConfig:             filepath.Join(moduleDir, "config.json"),
		LogFile:                   defaultLogFileForPlatform(moduleDir),
		TopOut:                    35,
		RussiaExitMax:             0,
		SkipExitCountryRename:     false,
		SkipGeoIPLookup:           false,
		SubscriptionUseTextproxy:  false,
		SubscriptionTextproxyLang: "de-de",
		Peer:                     "",
		Listen:                   "127.0.0.1:9000",
		VKTunnelCaptchaWaitSec:   15,
		VlessThreads:             1,
		ParserListen:             "0.0.0.0:8080",
		ParserRefreshURL:         "http://127.0.0.1:8080",
		SocksHost:                "127.0.0.1",
		SocksPort:                1180,
		SocksWaitSec:             25,
		SocksHTTPWarmupSec:       4,
		SocksProbeURL:            "http://connectivitycheck.gstatic.com/generate_204",
		SocksProbeMaxSec:         25,
		VKStartRetryMax:          3,
		VKStartRetrySleepSec:      5,
		SocksVKRestartMax:        2,
		SocksFailRestartSing:     1,
		BootInitialRefresh:       1,
		BootInitialRefreshDelaySec: 25,
		BootStartVK:              1,
		ActionMenuVolSec:         45,
		WifiPrefix:               "wlan",
		NotifyEnable:             1,
		BalanceEnable:            1,
		BalanceIntervalSec:       30,
		ClashAPIAddr:             "127.0.0.1:9090",
		ClashAPISecret:           "REPLACE_WITH_YOUR_CLASH_API_SECRET",
		BalanceGroup:             "GLOBAL",
		BalanceProbeURL:          "https://x.com",
		BalanceProbeTimeoutMS:    4000,
		BoxSingboxTemplate:       "box_config_template.json",
		BoxSingboxOutput:         "/data/adb/box/sing-box/config.json",
		BoxSingboxServiceScript:  "/data/adb/box/scripts/box.service",
		BatchProbeEnable:         false,
		BatchProbeSize:           15,
		BatchProbeTimeoutMS:      5000,
	}
}

func shellQuote(s string) string {
	return `'` + strings.ReplaceAll(s, `'`, `'\''`) + `'`
}

// exportShellConfig печатает присваивания для mir_tunnel_config.sh (eval).
func exportShellConfig(moduleDir string) {
	cfg := loadUserConfig(moduleDir)
	applyTargetSubnetsFromEnv(&cfg)
	applyTopOutFromEnv(&cfg)
	applyLocalSubscriptionURLFromEnv(&cfg)
	if strings.TrimSpace(cfg.LocalSubscriptionURL) == "" {
		base := strings.TrimSuffix(strings.TrimSpace(cfg.ParserRefreshURL), "/")
		if base != "" {
			cfg.LocalSubscriptionURL = base + "/sub"
		}
	}
	applyBoxSingboxPathsFromEnv(&cfg)
	cfg.defaults()
	cfg.applyOutputModeSideEffects(moduleDir)

	fmt.Printf("MIR_TUNNEL_MODE_SUB=%d\n", bool01(cfg.outputModeSub()))
	fmt.Printf("MIR_TUNNEL_MODE_CONF_FILE=%d\n", bool01(cfg.outputModeConfFile()))
	fmt.Printf("ENABLED_MODES=%s\n", shellQuote(enabledModesLabel(&cfg)))

	fmt.Printf("PEER=%s\n", shellQuote(cfg.Peer))
	fmt.Printf("VK_LINK=%s\n", shellQuote(cfg.VKLink))
	fmt.Printf("LISTEN=%s\n", shellQuote(cfg.Listen))
	fmt.Printf("VK_TUNNEL_CAPTCHA_WAIT_SEC=%d\n", cfg.VKTunnelCaptchaWaitSec)
	fmt.Printf("VLESS_THREADS=%d\n", cfg.VlessThreads)
	fmt.Printf("PARSER_LISTEN=%s\n", shellQuote(cfg.ParserListen))
	fmt.Printf("PARSER_REFRESH_URL=%s\n", shellQuote(strings.TrimSuffix(cfg.ParserRefreshURL, "/")))
	fmt.Printf("SOCKS_HOST=%s\n", shellQuote(cfg.SocksHost))
	fmt.Printf("SOCKS_PORT=%d\n", cfg.SocksPort)
	fmt.Printf("SOCKS_WAIT_SEC=%d\n", cfg.SocksWaitSec)
	fmt.Printf("SOCKS_HTTP_WARMUP_SEC=%d\n", cfg.SocksHTTPWarmupSec)
	fmt.Printf("SOCKS_PROBE_URL=%s\n", shellQuote(cfg.SocksProbeURL))
	fmt.Printf("SOCKS_PROBE_MAX_SEC=%d\n", cfg.SocksProbeMaxSec)
	fmt.Printf("VK_START_RETRY_MAX=%d\n", cfg.VKStartRetryMax)
	fmt.Printf("VK_START_RETRY_SLEEP_SEC=%d\n", cfg.VKStartRetrySleepSec)
	fmt.Printf("SOCKS_VK_RESTART_MAX=%d\n", cfg.SocksVKRestartMax)
	fmt.Printf("SOCKS_FAIL_RESTART_SING=%d\n", cfg.SocksFailRestartSing)
	fmt.Printf("REFRESH_INTERVAL_SEC=%d\n", cfg.RefreshIntervalSec)
	fmt.Printf("BOOT_INITIAL_REFRESH=%d\n", cfg.BootInitialRefresh)
	fmt.Printf("BOOT_INITIAL_REFRESH_DELAY_SEC=%d\n", cfg.BootInitialRefreshDelaySec)
	fmt.Printf("BOOT_START_VK=%d\n", cfg.BootStartVK)
	fmt.Printf("ACTION_MENU_VOL_SEC=%d\n", cfg.ActionMenuVolSec)
	fmt.Printf("MIR_TUNNEL_WIFI_PREFIX=%s\n", shellQuote(cfg.WifiPrefix))
	fmt.Printf("NOTIFY_ENABLE=%d\n", cfg.NotifyEnable)
	fmt.Printf("BALANCE_ENABLE=%d\n", cfg.BalanceEnable)
	fmt.Printf("BALANCE_INTERVAL_SEC=%d\n", cfg.BalanceIntervalSec)
	fmt.Printf("CLASH_API_ADDR=%s\n", shellQuote(cfg.ClashAPIAddr))
	fmt.Printf("CLASH_API_SECRET=%s\n", shellQuote(cfg.ClashAPISecret))
	fmt.Printf("BALANCE_GROUP=%s\n", shellQuote(cfg.BalanceGroup))
	fmt.Printf("BALANCE_PROBE_URL=%s\n", shellQuote(cfg.BalanceProbeURL))
	fmt.Printf("BALANCE_PROBE_TIMEOUT_MS=%d\n", cfg.BalanceProbeTimeoutMS)
	if len(cfg.TargetSubnets) > 0 {
		fmt.Printf("MIR_TUNNEL_TARGET_SUBNETS=%s\n", shellQuote(strings.Join(cfg.TargetSubnets, ",")))
		fmt.Println("export MIR_TUNNEL_TARGET_SUBNETS")
	}
	if s := strings.TrimSpace(cfg.CIDRWhitelistPath); s != "" {
		fmt.Printf("MIR_TUNNEL_CIDR_WHITELIST=%s\n", shellQuote(resolveBoxPath(moduleDir, s)))
		fmt.Println("export MIR_TUNNEL_CIDR_WHITELIST")
	}
	fmt.Printf("MIR_TUNNEL_TOP_OUT=%d\n", cfg.TopOut)
	fmt.Println("export MIR_TUNNEL_TOP_OUT")
	fmt.Printf("MIR_TUNNEL_SUBSCRIPTION_USE_TEXTPROXY=%d\n", bool01(cfg.SubscriptionUseTextproxy))
	fmt.Println("export MIR_TUNNEL_SUBSCRIPTION_USE_TEXTPROXY")
	if s := strings.TrimSpace(cfg.LocalSubscriptionURL); s != "" {
		fmt.Printf("MIR_TUNNEL_LOCAL_SUBSCRIPTION_URL=%s\n", shellQuote(s))
		fmt.Println("export MIR_TUNNEL_LOCAL_SUBSCRIPTION_URL")
	}
	if s := strings.TrimSpace(cfg.BoxSingboxTemplate); s != "" {
		fmt.Printf("MIR_TUNNEL_BOX_SINGBOX_TEMPLATE=%s\n", shellQuote(resolveBoxPath(moduleDir, s)))
	}
	if s := strings.TrimSpace(cfg.BoxSingboxOutput); s != "" {
		fmt.Printf("MIR_TUNNEL_BOX_SINGBOX_OUTPUT=%s\n", shellQuote(s))
	}
	if s := strings.TrimSpace(cfg.BoxSingboxServiceScript); s != "" {
		fmt.Printf("MIR_TUNNEL_BOX_SINGBOX_SERVICE_SCRIPT=%s\n", shellQuote(s))
	}
}

func saveUserConfig(moduleDir string, cfg *fileConfig) error {
	path := filepath.Join(moduleDir, parserSubscriptionsFileName)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		alt := filepath.Join(moduleDir, "config.json")
		if _, errAlt := os.Stat(alt); errAlt == nil {
			path = alt
		}
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0644)
}

