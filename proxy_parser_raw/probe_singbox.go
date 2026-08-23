package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	singboxProbeSemMu sync.Mutex
	singboxProbeSem   chan struct{}
	singboxProbeSemN  int
)

// defaultSingboxBinForProbe: бинарник sing-box для одноразовой проверки узла (не путать с -singbox путём к JSON модуля).
// Сначала модуль — не Box: при работающем Box (TUN, clash_api :9090, cache_file) отдельный процесс Box-бинарника
// и десятки параллельных run часто дают «socks not ready» и 0 рабочих; порты 1180/9090 проба не занимает.
func defaultSingboxBinForProbe(moduleDir string) string {
	if p := strings.TrimSpace(os.Getenv("MIR_TUNNEL_PROBE_SINGBOX_BIN")); p != "" {
		return p
	}
	if p := strings.TrimSpace(os.Getenv("SINGBOX_PATH")); p != "" {
		return p
	}
	if strings.TrimSpace(moduleDir) != "" {
		p := filepath.Join(moduleDir, "system/bin/sing-box")
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	if fi, err := os.Stat("/data/adb/box/bin/sing-box"); err == nil && !fi.IsDir() {
		return "/data/adb/box/bin/sing-box"
	}
	if fi, err := os.Stat("/system/bin/sing-box"); err == nil && !fi.IsDir() {
		return "/system/bin/sing-box"
	}
	if p, err := exec.LookPath("sing-box"); err == nil {
		return p
	}
	return "sing-box"
}

// DNS для sing-box probe: не "local" (в дочернем процессе на Android часто пусто → 0 рабочих узлов).
func probeDNSUDPHost() string {
	if h := strings.TrimSpace(os.Getenv("MIR_TUNNEL_PROBE_DNS_HOST")); h != "" {
		return h
	}
	return "9.9.9.9"
}

const defaultProbeSingboxMaxParallel = 4

// probeSingboxMaxParallel: сколько процессов sing-box run могут идти одновременно.
// Приоритет: env MIR_TUNNEL_PROBE_SINGBOX_MAX_PARALLEL → probe_singbox_max_parallel в JSON → max_workers → 4.
func probeSingboxMaxParallel(cfg *fileConfig) int {
	if v := strings.TrimSpace(os.Getenv("MIR_TUNNEL_PROBE_SINGBOX_MAX_PARALLEL")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	if cfg != nil && cfg.ProbeSingboxMaxParallel > 0 {
		return cfg.ProbeSingboxMaxParallel
	}
	if cfg != nil && cfg.MaxWorkers > 0 {
		return cfg.MaxWorkers
	}
	return defaultProbeSingboxMaxParallel
}

func resetSingboxProbeSem(n int) {
	if n < 1 {
		n = 1
	}
	singboxProbeSemMu.Lock()
	defer singboxProbeSemMu.Unlock()
	if singboxProbeSem != nil && singboxProbeSemN == n {
		return
	}
	singboxProbeSem = make(chan struct{}, n)
	singboxProbeSemN = n
}

func singboxProbeStartupWait(cfg *fileConfig) time.Duration {
	if v := strings.TrimSpace(os.Getenv("MIR_TUNNEL_PROBE_SINGBOX_STARTUP_SEC")); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 4 {
			return time.Duration(f * float64(time.Second))
		}
	}
	base := cfg.XrayStartupWaitSec
	if base <= 0 {
		base = 8
	}
	w := base * 1.5
	if w < 12 {
		w = 12
	}
	return time.Duration(w * float64(time.Second))
}

func buildProbeSingboxRoot(v *Vless, socksPort int, bindIface, logLevel string) (map[string]any, error) {
	nodeOut, err := proxyToSingboxOutbound(v, "node")
	if err != nil {
		return nil, err
	}
	sanitizeSingboxOutbound(nodeOut)
	if s := strings.TrimSpace(bindIface); s != "" {
		nodeOut["bind_interface"] = s
	}
	// sing-box 1.14+: домен в server требует domain_resolver. Если server уже IP — resolver не нужен.
	if sh, ok := nodeOut["server"].(string); ok && net.ParseIP(sh) == nil {
		nodeOut["domain_resolver"] = "probe-dns"
	}
	if logLevel == "" {
		logLevel = "error"
	}
	directOut := map[string]any{"type": "direct", "tag": "direct"}
	if s := strings.TrimSpace(bindIface); s != "" {
		// И direct (DNS к probe-dns), и node — с одного iface; иначе DoH/UDP DNS может уйти в TUN Box.
		directOut["bind_interface"] = s
	}
	root := map[string]any{
		"log": map[string]any{
			"level":     logLevel,
			"timestamp": false,
		},
		"inbounds": []any{
			map[string]any{
				"type":        "socks",
				"tag":         "socks-in",
				"listen":      "127.0.0.1",
				"listen_port": socksPort,
			},
		},
		"outbounds": []any{
			nodeOut,
			directOut,
		},
		"route": map[string]any{
			"final":                 "node",
			"auto_detect_interface": false,
		},
	}
	if _, ok := nodeOut["domain_resolver"]; ok {
		// Без detour: DNS к 9.9.9.9 может пойти по route.final=node → VLESS ещё до резолва имени узла (0 рабочих).
		root["dns"] = map[string]any{
			"servers": []any{
				map[string]any{
					"type":        "udp",
					"tag":         "probe-dns",
					"server":      probeDNSUDPHost(),
					"server_port": 53,
					"detour":      "direct",
				},
			},
			"final": "probe-dns",
		}
		rt := root["route"].(map[string]any)
		rt["default_domain_resolver"] = "probe-dns"
	}
	if s := strings.TrimSpace(bindIface); s != "" {
		rt := root["route"].(map[string]any)
		rt["override_android_vpn"] = false
		rt["auto_detect_interface"] = false
	}
	return root, nil
}

// testVlessViaSingbox: как testVlessViaXray — временный sing-box, SOCKS inbound, GET test_urls.
func testVlessViaSingbox(ctx context.Context, singboxBin string, v *Vless, cfg *fileConfig, startupWait, testTimeout time.Duration, bindIface string) probeResult {
	if singboxProbeSem == nil {
		resetSingboxProbeSem(probeSingboxMaxParallel(cfg))
	}
	select {
	case singboxProbeSem <- struct{}{}:
		defer func() { <-singboxProbeSem }()
	case <-ctx.Done():
		return probeResult{Why: "context: " + ctx.Err().Error()}
	}

	logLevel := cfg.XrayLogLevel
	if strings.TrimSpace(singboxBin) == "" {
		return probeResult{Why: "sing-box binary path empty"}
	}
	if startupWait <= 0 {
		startupWait = singboxProbeStartupWait(cfg)
	}
	vp := *v
	if strings.TrimSpace(vp.IP) == "" {
		if ip := resolveHost(vp.Host); ip != "" {
			vp.IP = ip
		}
	}
	socksPort, err := reserveProbeSocksPort()
	if err != nil {
		return probeResult{Why: "listen free port: " + err.Error()}
	}

	root, err := buildProbeSingboxRoot(&vp, socksPort, bindIface, logLevel)
	if err != nil {
		return probeResult{Why: "build sing-box json: " + err.Error()}
	}
	raw, err := json.Marshal(root)
	if err != nil {
		return probeResult{Why: "marshal sing-box json: " + err.Error()}
	}
	tmpDir := probeTempDir(os.Getenv("MIR_TUNNEL_MODULE_DIR"))
	cfgPath := filepath.Join(tmpDir, fmt.Sprintf("singbox_probe_%d.json", socksPort))
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		return probeResult{Why: "write temp sing-box config: " + err.Error()}
	}
	defer os.Remove(cfgPath)

	sbLogPath := filepath.Join(tmpDir, fmt.Sprintf("singbox_probe_%d.log", socksPort))
	lf, err := os.Create(sbLogPath)
	if err != nil {
		return probeResult{Why: "create sing-box log: " + err.Error()}
	}
	defer func() {
		lf.Close()
		_ = os.Remove(sbLogPath)
	}()

	cmd := exec.CommandContext(ctx, singboxBin, "run", "-c", cfgPath)
	cmd.Stdout = lf
	cmd.Stderr = lf
	if err := cmd.Start(); err != nil {
		return probeResult{Why: fmt.Sprintf("sing-box start (%s): %s", singboxBin, err.Error())}
	}
	defer func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()

	if !waitProbeSocksListen(ctx, socksPort, time.Now().Add(startupWait)) {
		tail := readLogTail(sbLogPath, 2000)
		if tail == "" {
			return probeResult{Why: fmt.Sprintf("socks inbound not ready on :%d (sing-box %s exited or no listen); не clash_api/1180 — отдельный конфиг", socksPort, singboxBin)}
		}
		return probeResult{Why: fmt.Sprintf("socks :%d not ready (%s): %s", socksPort, singboxBin, tail)}
	}
	tr, err := socksHTTPTransport(socksPort)
	if err != nil {
		return probeResult{Why: "socks5 dialer: " + err.Error()}
	}
	fallbackIP := strings.TrimSpace(vp.IP)
	if fallbackIP == "" {
		fallbackIP = resolveHost(vp.Host)
	}
	return probeHTTPViaSocks(ctx, tr, cfg, testTimeout, "sing-box ", fallbackIP)
}

// normalizeProbeEngine: в JSON часто "sing-box", внутри — "singbox".
func normalizeProbeEngine(s string) string {
	switch strings.TrimSpace(strings.ToLower(s)) {
	case "sing-box", "singbox":
		return "singbox"
	case "xray":
		return "xray"
	default:
		return ""
	}
}

func applyProbeEngineFromEnv(cfg *fileConfig) {
	switch normalizeProbeEngine(os.Getenv("MIR_TUNNEL_PROBE_ENGINE")) {
	case "singbox":
		cfg.ProbeEngine = "singbox"
	case "xray":
		cfg.ProbeEngine = "xray"
	}
}

// applyProbeEngineFromChoiceFile: .probe_engine_choice (меню «Действия»), как do_refresh для HTTP /refresh.
func applyProbeEngineFromChoiceFile(moduleDir string, cfg *fileConfig) {
	if strings.TrimSpace(os.Getenv("MIR_TUNNEL_PROBE_ENGINE")) != "" {
		return
	}
	mod := strings.TrimSpace(moduleDir)
	if mod == "" {
		return
	}
	b, err := os.ReadFile(filepath.Join(mod, ".probe_engine_choice"))
	if err != nil {
		return
	}
	switch normalizeProbeEngine(string(b)) {
	case "singbox":
		cfg.ProbeEngine = "singbox"
	case "xray":
		cfg.ProbeEngine = "xray"
	}
}

// applyProbeEngineForRefresh: query > env > .probe_engine_choice > JSON; итог singbox | xray.
func applyProbeEngineForRefresh(cfg *fileConfig, query, moduleDir string) {
	if pe := normalizeProbeEngine(query); pe != "" {
		cfg.ProbeEngine = pe
		return
	}
	applyProbeEngineFromEnv(cfg)
	if strings.TrimSpace(os.Getenv("MIR_TUNNEL_PROBE_ENGINE")) == "" {
		applyProbeEngineFromChoiceFile(moduleDir, cfg)
	}
	if pe := normalizeProbeEngine(cfg.ProbeEngine); pe != "" {
		cfg.ProbeEngine = pe
	} else {
		cfg.ProbeEngine = "singbox"
	}
}

// capProbeSingboxParallelWhenVPN: только явный env (не режем сами при proxy0 — фон и Action должны совпадать).
func capProbeSingboxParallelWhenVPN(cfg *fileConfig, tunUp bool) {
	if !tunUp || !probeUsesSingbox(cfg) {
		return
	}
	v := strings.TrimSpace(os.Getenv("MIR_TUNNEL_PROBE_SINGBOX_MAX_PARALLEL"))
	if v == "" {
		return
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return
	}
	if cfg.ProbeSingboxMaxParallel <= 0 || cfg.ProbeSingboxMaxParallel > n {
		cfg.ProbeSingboxMaxParallel = n
	}
	debugf("VPN UP: sing-box probe parallel=%d (из MIR_TUNNEL_PROBE_SINGBOX_MAX_PARALLEL)", n)
}

func probeUsesSingbox(cfg *fileConfig) bool {
	return normalizeProbeEngine(cfg.ProbeEngine) == "singbox"
}

// applyBatchProbeFromEnv: batch probe enable/size/timeout из env.
func applyBatchProbeFromEnv(cfg *fileConfig) {
	if s := strings.TrimSpace(os.Getenv("MIR_TUNNEL_BATCH_PROBE_ENABLE")); s != "" {
		switch strings.ToLower(s) {
		case "1", "true", "yes", "on":
			cfg.BatchProbeEnable = true
		case "0", "false", "no", "off":
			cfg.BatchProbeEnable = false
		}
	}
	if s := strings.TrimSpace(os.Getenv("MIR_TUNNEL_BATCH_PROBE_SIZE")); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			cfg.BatchProbeSize = n
		}
	}
	if s := strings.TrimSpace(os.Getenv("MIR_TUNNEL_BATCH_PROBE_TIMEOUT_MS")); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			cfg.BatchProbeTimeoutMS = n
		}
	}
}

func runProbeVless(ctx context.Context, cfg *fileConfig, xrayPath, singboxBin string, v *Vless, startup, testTO time.Duration, bindIface string) probeResult {
	sc := strings.TrimSpace(v.Scheme)
	if sc == "" {
		sc = schemeVless
	}
	if sc != schemeVless {
		return testVlessViaSingbox(ctx, singboxBin, v, cfg, singboxProbeStartupWait(cfg), testTO, bindIface)
	}
	if probeUsesSingbox(cfg) {
		return testVlessViaSingbox(ctx, singboxBin, v, cfg, singboxProbeStartupWait(cfg), testTO, bindIface)
	}
	return testVlessViaXray(ctx, xrayPath, v, cfg, startup, testTO, bindIface)
}

// capProbeWorkersForEngine: для sing-box число горутин = число одновременных sing-box run (из конфига).
func capProbeWorkersForEngine(cfg *fileConfig, workers int) int {
	if !probeUsesSingbox(cfg) {
		return workers
	}
	cap := probeSingboxMaxParallel(cfg)
	if workers > cap {
		return cap
	}
	if workers < 1 {
		return 1
	}
	return workers
}

// ─── Batch probe: один sing-box + clash API delay ───────────────────────────

const batchProbeSelectorTag = "BATCH"

// buildBatchProbeSingboxRoot: конфиг sing-box с N outbound'ами в selector для batch-пробинга.
// clash_api слушает на apiPort, SOCKS на socksPort.
func buildBatchProbeSingboxRoot(proxies []*Vless, socksPort, apiPort int, bindIface, logLevel string) (map[string]any, error) {
	if len(proxies) == 0 {
		return nil, fmt.Errorf("batch probe: empty proxies")
	}
	if logLevel == "" {
		logLevel = "error"
	}

	var tags []string
	var outbounds []any
	for i, v := range proxies {
		tag := fmt.Sprintf("p%d", i+1)
		out, err := proxyToSingboxOutbound(v, tag)
		if err != nil {
			log.Printf("batch probe: skip proxy %s:%s — %v", v.Host, v.Port, err)
			continue
		}
		sanitizeSingboxOutbound(out)
		if s := strings.TrimSpace(bindIface); s != "" {
			out["bind_interface"] = s
		}
		// sing-box 1.14+: domain в server требует domain_resolver.
		if sh, ok := out["server"].(string); ok && net.ParseIP(sh) == nil {
			out["domain_resolver"] = "batch-dns"
		}
		tags = append(tags, tag)
		outbounds = append(outbounds, out)
	}

	if len(tags) == 0 {
		return nil, fmt.Errorf("batch probe: all proxies failed to build outbounds")
	}

	selectorTags := append(append([]string{}, tags...), "direct")
	selector := map[string]any{
		"type":      "selector",
		"tag":       batchProbeSelectorTag,
		"outbounds": selectorTags,
		"default":   tags[0],
	}

	allOutbounds := append([]any{selector}, outbounds...)
	allOutbounds = append(allOutbounds, map[string]any{"type": "direct", "tag": "direct"})

	rt := map[string]any{
		"final":                 batchProbeSelectorTag,
		"auto_detect_interface": false,
	}
	if s := strings.TrimSpace(bindIface); s != "" {
		rt["override_android_vpn"] = false
	}

	root := map[string]any{
		"log": map[string]any{
			"level":     logLevel,
			"timestamp": false,
		},
		"inbounds": []any{
			map[string]any{
				"type":        "socks",
				"tag":         "socks-in",
				"listen":      "127.0.0.1",
				"listen_port": socksPort,
			},
		},
		"experimental": map[string]any{
			"clash_api": map[string]any{
				"external_controller": fmt.Sprintf("127.0.0.1:%d", apiPort),
			},
		},
		"outbounds": allOutbounds,
		"route":     rt,
	}

	// DNS нужен если есть domain в server outbound'ов.
	hasDomain := false
	for _, o := range outbounds {
		if m, ok := o.(map[string]any); ok {
			if sh, ok := m["server"].(string); ok && net.ParseIP(sh) == nil {
				hasDomain = true
				break
			}
		}
	}
	if hasDomain {
		root["dns"] = map[string]any{
			"servers": []any{
				map[string]any{
					"type":        "udp",
					"tag":         "batch-dns",
					"server":      probeDNSUDPHost(),
					"server_port": 53,
					"detour":      "direct",
				},
			},
			"final": "batch-dns",
		}
		rt["default_domain_resolver"] = "batch-dns"
	}

	return root, nil
}

// probeBatchViaClashAPI: GET /group/BATCH/delay?url=...&timeout=... → map[tag]delay_ms.
// 0 = нет ответа / таймаут / ошибка.
func probeBatchViaClashAPI(ctx context.Context, apiHost string, apiPort int, probeURL string, timeoutMS int) (map[string]int, error) {
	delayURL := fmt.Sprintf("http://%s:%d/group/%s/delay?url=%s&timeout=%d", apiHost, apiPort, batchProbeSelectorTag, url.QueryEscape(probeURL), timeoutMS)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, delayURL, nil)
	if err != nil {
		return nil, fmt.Errorf("batch delay build request: %w", err)
	}
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("batch delay HTTP: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 65536))
	if err != nil {
		return nil, fmt.Errorf("batch delay read body: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("batch delay HTTP %d: %s", resp.StatusCode, string(body))
	}

	return parseClashDelayJSON(body), nil
}

// parseClashDelayJSON: {"tag1": 123, "tag2": 0, ...} → map[string]int.
func parseClashDelayJSON(data []byte) map[string]int {
	result := make(map[string]int)
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return result
	}
	for k, v := range m {
		switch x := v.(type) {
		case float64:
			result[k] = int(x)
		case json.Number:
			n, _ := x.Int64()
			result[k] = int(n)
		}
	}
	return result
}

// testBatchViaSingbox: запускает ОДИН sing-box с N outbound'ами, пробует через clash API delay.
// Возвращает []probeResult для каждого прокси в батче (порядок соответствует proxies).
func testBatchViaSingbox(ctx context.Context, singboxBin string, proxies []*Vless, cfg *fileConfig, bindIface string) []probeResult {
	results := make([]probeResult, len(proxies))
	if len(proxies) == 0 {
		return results
	}
	if strings.TrimSpace(singboxBin) == "" {
		for i := range results {
			results[i] = probeResult{Why: "sing-box binary path empty"}
		}
		return results
	}

	socksPort, err := reserveProbeSocksPort()
	if err != nil {
		for i := range results {
			results[i] = probeResult{Why: "reserve socks port: " + err.Error()}
		}
		return results
	}
	apiPort, err := reserveProbeAPIPort()
	if err != nil {
		for i := range results {
			results[i] = probeResult{Why: "reserve api port: " + err.Error()}
		}
		return results
	}

	logLevel := cfg.XrayLogLevel
	root, err := buildBatchProbeSingboxRoot(proxies, socksPort, apiPort, bindIface, logLevel)
	if err != nil {
		for i := range results {
			results[i] = probeResult{Why: "build batch config: " + err.Error()}
		}
		return results
	}

	raw, err := json.Marshal(root)
	if err != nil {
		for i := range results {
			results[i] = probeResult{Why: "marshal batch config: " + err.Error()}
		}
		return results
	}

	tmpDir := probeTempDir(os.Getenv("MIR_TUNNEL_MODULE_DIR"))
	cfgPath := filepath.Join(tmpDir, fmt.Sprintf("singbox_batch_%d.json", socksPort))
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		for i := range results {
			results[i] = probeResult{Why: "write batch config: " + err.Error()}
		}
		return results
	}
	// Оставляем batch config для диагностики (не удаляем).
	// Последний файл всегда доступен в /data/local/tmp/singbox_batch_*.json

	sbLogPath := filepath.Join(tmpDir, fmt.Sprintf("singbox_batch_%d.log", socksPort))
	lf, err := os.Create(sbLogPath)
	if err != nil {
		for i := range results {
			results[i] = probeResult{Why: "create batch log: " + err.Error()}
		}
		return results
	}
	// Оставляем batch log для диагностики.
	defer func() {
		lf.Close()
	}()

	cmd := exec.CommandContext(ctx, singboxBin, "run", "-c", cfgPath)
	cmd.Stdout = lf
	cmd.Stderr = lf
	if err := cmd.Start(); err != nil {
		for i := range results {
			results[i] = probeResult{Why: fmt.Sprintf("batch sing-box start: %s", err.Error())}
		}
		return results
	}
	defer func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()

	startupWait := singboxProbeStartupWait(cfg)
	if !waitProbeSocksListen(ctx, socksPort, time.Now().Add(startupWait)) {
		tail := readLogTail(sbLogPath, 2000)
		why := fmt.Sprintf("batch socks :%d not ready (sing-box %s)", socksPort, singboxBin)
		if tail != "" {
			why += ": " + tail
		}
		for i := range results {
			results[i] = probeResult{Why: why}
		}
		return results
	}

	// Ждём clash API readiness.
	apiAddr := fmt.Sprintf("127.0.0.1:%d", apiPort)
	apiReady := false
	for i := 0; i < 30; i++ {
		if ctx.Err() != nil {
			break
		}
		c, err := net.DialTimeout("tcp", apiAddr, 200*time.Millisecond)
		if err == nil {
			_ = c.Close()
			apiReady = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !apiReady {
		for i := range results {
			results[i] = probeResult{Why: fmt.Sprintf("batch clash_api :%d not ready", apiPort)}
		}
		return results
	}

	probeURL := strings.TrimSpace(cfg.SocksProbeURL)
	if probeURL == "" {
		probeURL = "https://ipinfo.io/json"
	}
	delayMap, err := probeBatchViaClashAPI(ctx, "127.0.0.1", apiPort, probeURL, cfg.BatchProbeTimeoutMS)
	if err != nil {
		for i := range results {
			results[i] = probeResult{Why: "batch delay: " + err.Error()}
		}
		return results
	}

	// direct всегда с delay 0 — пропускаем.
	for i, v := range proxies {
		tag := fmt.Sprintf("p%d", i+1)
		delay, ok := delayMap[tag]
		if !ok || delay <= 0 {
			results[i] = probeResult{Why: fmt.Sprintf("batch delay=%d (tag=%s)", delay, tag)}
			continue
		}
		results[i] = probeResult{
			OK:   true,
			MS:   float64(delay),
			ExitIP: v.IP,
		}
	}

	debugf("batch probe: %d proxies, %d passed, socks=%d api=%d", len(proxies), countPassed(results), socksPort, apiPort)
	return results
}

func countPassed(results []probeResult) int {
	n := 0
	for _, r := range results {
		if r.OK {
			n++
		}
	}
	return n
}
