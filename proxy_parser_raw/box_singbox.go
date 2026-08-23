package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	boxIncrementalMu      sync.Mutex
	boxLastWrittenProxies int
	boxLastWriteTime      time.Time
)

// boxTemplateCache: кэш прочитанного и распарсенного шаблона Box.
type boxTemplateCache struct {
	mu         sync.Mutex
	tplPath    string
	raw        []byte
	parsedRoot map[string]any
	globalTag  string
}

var boxTplCache = &boxTemplateCache{}

func (c *boxTemplateCache) get(tplPath string) ([]byte, map[string]any, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tplPath == tplPath && c.raw != nil {
		return c.raw, c.parsedRoot, c.globalTag, nil
	}
	raw, err := os.ReadFile(tplPath)
	if err != nil {
		return nil, nil, "", err
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, nil, "", fmt.Errorf("невалидный JSON: %w", err)
	}
	tag := selectorTagFromBoxTemplate(root)
	c.tplPath = tplPath
	c.raw = raw
	c.parsedRoot = root
	c.globalTag = tag
	return raw, root, tag, nil
}

// boxSingboxPaths: из parser_subscriptions.json и/или env MIR_TUNNEL_BOX_SINGBOX_*.
func applyBoxSingboxPathsFromEnv(cfg *fileConfig) {
	if strings.TrimSpace(os.Getenv("MIR_TUNNEL_BOX_SINGBOX_DISABLE")) == "1" {
		cfg.BoxSingboxTemplate = ""
		cfg.BoxSingboxOutput = ""
		return
	}
	if s := strings.TrimSpace(os.Getenv("MIR_TUNNEL_BOX_SINGBOX_TEMPLATE")); s != "" {
		cfg.BoxSingboxTemplate = s
	}
	if s := strings.TrimSpace(os.Getenv("MIR_TUNNEL_BOX_SINGBOX_OUTPUT")); s != "" {
		cfg.BoxSingboxOutput = s
	}
	if s := strings.TrimSpace(os.Getenv("MIR_TUNNEL_BOX_SINGBOX_SERVICE_SCRIPT")); s != "" {
		cfg.BoxSingboxServiceScript = s
	}
}

const defaultBoxServiceScript = "/data/adb/box/scripts/box.service"

func boxSingboxShouldRestart(cfg *fileConfig) bool {
	if v := strings.TrimSpace(os.Getenv("MIR_TUNNEL_BOX_SINGBOX_RESTART")); v != "" {
		switch strings.ToLower(v) {
		case "0", "false", "no", "off":
			return false
		case "1", "true", "yes", "on":
			return true
		}
	}
	if cfg.BoxSingboxRestart != nil {
		return *cfg.BoxSingboxRestart
	}
	return true
}

// boxSingboxRestartOnIncremental: restart Box при каждом новом узле во время probe.
// По умолчанию false — во время probe только пишем config.json; restart надёжнее в конце refresh
// (Box часто не успевает остановить sing-box при параллельном probe). Env: MIR_TUNNEL_BOX_SINGBOX_INCREMENTAL_RESTART=1.
func boxSingboxRestartOnIncremental(cfg *fileConfig) bool {
	if v := strings.TrimSpace(os.Getenv("MIR_TUNNEL_BOX_SINGBOX_INCREMENTAL_RESTART")); v != "" {
		switch strings.ToLower(v) {
		case "0", "false", "no", "off":
			return false
		case "1", "true", "yes", "on":
			return true
		}
	}
	if cfg.BoxSingboxIncrementalRestart != nil {
		return *cfg.BoxSingboxIncrementalRestart
	}
	return false
}

func runBoxServiceCommand(cfg *fileConfig, action string) error {
	action = strings.TrimSpace(action)
	if action == "" {
		return fmt.Errorf("empty box.service action")
	}
	script := strings.TrimSpace(cfg.BoxSingboxServiceScript)
	if script == "" {
		script = defaultBoxServiceScript
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	if os.Geteuid() == 0 {
		cmd = exec.CommandContext(ctx, script, action)
	} else {
		cmd = exec.CommandContext(ctx, "su", "-c", script+" "+action)
	}
	out, err := cmd.CombinedOutput()
	sout := strings.TrimSpace(string(out))
	if err != nil {
		return fmt.Errorf("%s %s: %w %s", script, action, err, sout)
	}
	if sout != "" {
		log.Printf("mir-tunnel box sing-box: %s %s ok (%s)", script, action, sout)
	} else {
		log.Printf("mir-tunnel box sing-box: %s %s ok", script, action)
	}
	return nil
}

func runBoxServiceRestart(cfg *fileConfig) {
	if err := runBoxServiceCommand(cfg, "restart"); err != nil {
		log.Printf("mir-tunnel box sing-box: %v", err)
	}
}

// probePauseBoxForClearnet: только при MIR_TUNNEL_PROBE_PAUSE_BOX=1 (фон при UP proxy0 и так работает).
func probePauseBoxForClearnet(cfg *fileConfig) bool {
	if strings.TrimSpace(os.Getenv("MIR_TUNNEL_PROBE_PAUSE_BOX")) != "1" {
		return false
	}
	if err := runBoxServiceCommand(cfg, "stop"); err != nil {
		log.Printf("mir-tunnel probe: Box stop для clearnet probe: %v", err)
		return false
	}
	// Дать TUN/proxy0 опуститься.
	time.Sleep(2 * time.Second)
	return true
}

func resolveBoxPath(moduleDir, p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	if strings.TrimSpace(moduleDir) == "" {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(moduleDir, p))
}

var boxTagSanitize = regexp.MustCompile(`[^a-zA-Z0-9_.-]+`)

func sanitizeBoxOutboundTag(name string, idx int) string {
	s := strings.TrimSpace(name)
	if s == "" {
		return fmt.Sprintf("p%d", idx+1)
	}
	s = boxTagSanitize.ReplaceAllString(s, "_")
	if len(s) > 48 {
		s = s[:48]
	}
	if s == "" || s == "_" {
		return fmt.Sprintf("p%d", idx+1)
	}
	return s
}

func uniqueBoxTag(base string, used map[string]int) string {
	n := used[base]
	used[base] = n + 1
	if n == 0 {
		return base
	}
	return fmt.Sprintf("%s_%d", base, n+1)
}

func selectorTagFromBoxTemplate(root map[string]any) string {
	obs, ok := root["outbounds"].([]any)
	if !ok || len(obs) == 0 {
		return "GLOBAL"
	}
	m, ok := obs[0].(map[string]any)
	if !ok {
		return "GLOBAL"
	}
	if strings.EqualFold(fmt.Sprint(m["type"]), "selector") {
		if t, ok := m["tag"].(string); ok && strings.TrimSpace(t) != "" {
			return strings.TrimSpace(t)
		}
	}
	return "GLOBAL"
}

// vlessToSingboxOutbound: vless:// → sing-box outbound (схема как в sing-box docs).
func vlessToSingboxOutbound(v *Vless, tag string) (map[string]any, error) {
	port, err := strconv.Atoi(strings.TrimSpace(v.Port))
	if err != nil || port <= 0 || port >= 65536 {
		return nil, fmt.Errorf("bad port %q", v.Port)
	}
	p := parseQuery(v.Params)
	encryption := strings.TrimSpace(p["encryption"])
	if encryption == "" {
		encryption = "none"
	}
	security := strings.ToLower(strings.TrimSpace(p["security"]))
	if security == "" {
		security = "none"
	}
	network := strings.ToLower(strings.TrimSpace(p["type"]))
	if network == "" {
		network = "tcp"
	}

	// sing-box 1.14+: dial по домену в server требует domain_resolver; если уже есть IP (после resolve в refresh) — делаем dial по IP, SNI/host из URI не трогаем.
	serverHost := strings.TrimSpace(v.Host)
	if ip := strings.TrimSpace(v.IP); ip != "" && net.ParseIP(ip) != nil {
		serverHost = ip
	}

	out := map[string]any{
		"type":        "vless",
		"tag":         tag,
		"server":      serverHost,
		"server_port": port,
		"uuid":        v.UUID,
	}
	applySingboxDialToggles(out)
	if flow := strings.TrimSpace(p["flow"]); flow != "" {
		// sing-box поддерживает только xtls-rprx-vision; другие значения вызывают FATAL.
		switch flow {
		case "xtls-rprx-vision":
			out["flow"] = flow
		default:
			// пропускаем неподдерживаемые flow (xtls-rprx-vision-udp443 и т.д.)
		}
	}
	// encryption: sing-box vless не имеет этого поля; не добавляем.
	_ = encryption

	switch network {
	case "tcp", "udp", "tcp,udp":
		// default both; sing-box omits or set explicitly for tcp-only streams
	case "ws", "grpc", "http", "h2", "httpupgrade", "quic":
		// handled via transport
	default:
		// xhttp and unknown: try transport block; if build fails, error below
	}

	if security == "tls" || security == "reality" {
		tls := map[string]any{"enabled": true}
		sni := strings.TrimSpace(p["sni"])
		if sni == "" && network == "grpc" {
			// gRPC :authority в URI часто в authority=; sing-box transport.grpc не имеет поля authority (см. docs v2ray-transport).
			if a := strings.TrimSpace(p["authority"]); a != "" {
				sni = a
			}
		}
		if sni == "" {
			sni = v.Host
		}
		tls["server_name"] = sni

		if fp := strings.TrimSpace(p["fp"]); fp != "" {
			fpLower := strings.ToLower(fp)
			if knownSingboxFingerprints[fpLower] {
				tls["utls"] = map[string]any{"enabled": true, "fingerprint": fpLower}
			}
		} else if security == "reality" {
			tls["utls"] = map[string]any{"enabled": true, "fingerprint": "chrome"}
		}

		if alpn := strings.TrimSpace(p["alpn"]); alpn != "" {
			var al []any
			for _, a := range strings.Split(alpn, ",") {
				a = strings.TrimSpace(a)
				if a != "" {
					al = append(al, a)
				}
			}
			if len(al) > 0 {
				tls["alpn"] = al
			}
		}
		allow := strings.ToLower(strings.TrimSpace(p["allowInsecure"]))
		if allow == "1" || allow == "true" || allow == "yes" {
			tls["insecure"] = true
		}

		if security == "reality" {
			pbk := strings.TrimSpace(p["pbk"])
			if pbk == "" {
				return nil, fmt.Errorf("reality without pbk")
			}
			sid := strings.TrimSpace(p["sid"])
			tls["reality"] = map[string]any{
				"enabled":    true,
				"public_key": pbk,
				"short_id":   sid,
			}
		}
		out["tls"] = tls
	}

	if pe := strings.TrimSpace(p["packetEncoding"]); pe != "" {
		out["packet_encoding"] = pe
	}

	tport, err := vlessSingboxTransport(network, p, v)
	if err != nil {
		return nil, err
	}
	if tport != nil {
		out["transport"] = tport
	}

	return out, nil
}

func vlessSingboxTransport(network string, p map[string]string, v *Vless) (map[string]any, error) {
	switch network {
	case "tcp":
		if ht := strings.TrimSpace(p["headerType"]); ht != "" && !strings.EqualFold(ht, "none") {
			return map[string]any{
				"type": "http",
				"host": []any{v.Host},
				"path": "/",
			}, nil
		}
		return nil, nil
	case "ws":
		wsHost := strings.TrimSpace(p["host"])
		if wsHost == "" {
			wsHost = v.Host
		}
		wsPath := strings.TrimSpace(p["path"])
		if wsPath == "" {
			wsPath = "/"
		}
		h := map[string]any{}
		if wsHost != "" {
			h["Host"] = wsHost
		}
		return map[string]any{
			"type":    "ws",
			"path":    wsPath,
			"headers": h,
		}, nil
	case "grpc":
		gs := map[string]any{"type": "grpc"}
		if sn := strings.TrimSpace(p["serviceName"]); sn != "" {
			gs["service_name"] = sn
		}
		// authority= из vless URI — не ключ sing-box transport (ломает decode); при TLS см. server_name выше.
		return gs, nil
	case "http", "h2":
		hHost := strings.TrimSpace(p["host"])
		if hHost == "" {
			hHost = v.Host
		}
		hPath := strings.TrimSpace(p["path"])
		if hPath == "" {
			hPath = "/"
		}
		return map[string]any{
			"type": "http",
			"path": hPath,
			"host": []any{hHost},
		}, nil
	case "httpupgrade":
		uh := strings.TrimSpace(p["host"])
		if uh == "" {
			uh = v.Host
		}
		up := strings.TrimSpace(p["path"])
		if up == "" {
			up = "/"
		}
		return map[string]any{
			"type": "httpupgrade",
			"host": uh,
			"path": up,
		}, nil
	case "quic":
		return map[string]any{"type": "quic"}, nil
	case "xhttp":
		return nil, fmt.Errorf("transport xhttp: обновите sing-box или отключите такие узлы для box")
	default:
		if network != "" && network != "tcp" {
			return nil, fmt.Errorf("unsupported transport type %q", network)
		}
		return nil, nil
	}
}

func buildBoxOutbounds(lines []string, preferredDefault string) ([]any, error) {
	proxiesIn := proxyLinesOnly(lines)
	used := make(map[string]int)
	var tags []string
	var proxies []map[string]any
	for i, ln := range proxiesIn {
		v := parseProxyURI(ln)
		if v == nil {
			continue
		}
		base := sanitizeBoxOutboundTag(v.Name, i)
		tag := uniqueBoxTag(base, used)
		m, err := proxyToSingboxOutbound(v, tag)
		if err != nil {
			log.Printf("mir-tunnel box sing-box: пропуск строки: %v", err)
			continue
		}
		sanitizeSingboxOutbound(m)
		tags = append(tags, tag)
		proxies = append(proxies, m)
	}
	selTags := append(append([]string{}, tags...), "direct")
	def := "direct"
	if len(tags) > 0 {
		def = tags[0]
	}
	if pd := strings.TrimSpace(preferredDefault); pd != "" {
		for _, t := range tags {
			if t == pd {
				def = pd
				break
			}
		}
	}
	obs := []any{
		map[string]any{
			"type":      "selector",
			"tag":       "GLOBAL",
			"outbounds": selTags,
			"default":   def,
		},
	}
	for _, pr := range proxies {
		obs = append(obs, pr)
	}
	obs = append(obs, map[string]any{"type": "direct", "tag": "direct"})
	return obs, nil
}

// mergeBoxSingboxJSON: подставляет outbounds; tag селектора берётся из шаблона (первый outbound type=selector).
func mergeBoxSingboxJSON(template []byte, lines []string, preserve boxSelectorPreserve) ([]byte, error) {
	var root map[string]any
	if err := json.Unmarshal(template, &root); err != nil {
		return nil, fmt.Errorf("шаблон box_config_template.json: %w", err)
	}
	globalTag := selectorTagFromBoxTemplate(root)
	preferred := pickPreservedSelectorDefault(collectBoxProxyTags(lines), preserve)
	obs, err := buildBoxOutbounds(lines, preferred)
	if err != nil {
		return nil, err
	}
	// переименовать tag селектора под шаблон (GLOBAL и т.д.)
	if m, ok := obs[0].(map[string]any); ok {
		m["tag"] = globalTag
		if preferred != "" {
			m["default"] = preferred
		}
	}
	root["outbounds"] = obs
	return json.MarshalIndent(root, "", "  ")
}

func collectBoxProxyTags(lines []string) []string {
	proxiesIn := proxyLinesOnly(lines)
	used := make(map[string]int)
	var tags []string
	for i, ln := range proxiesIn {
		v := parseProxyURI(ln)
		if v == nil {
			continue
		}
		base := sanitizeBoxOutboundTag(v.Name, i)
		tags = append(tags, uniqueBoxTag(base, used))
	}
	return tags
}

// boxMinVlessLinesForWrite: минимум proxy URI для записи Box (vless/hy2/trojan).
// По умолчанию 1 — первый рабочий узел сразу в config.json. Переопределение: MIR_TUNNEL_BOX_SINGBOX_MIN_VLESS=2.
func boxMinVlessLinesForWrite() int {
	if s := strings.TrimSpace(os.Getenv("MIR_TUNNEL_BOX_SINGBOX_MIN_VLESS")); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n >= 0 {
			return n
		}
	}
	return 1
}

func resetBoxIncrementalWrite() {
	boxIncrementalMu.Lock()
	boxLastWrittenProxies = 0
	boxLastWriteTime = time.Time{}
	boxIncrementalMu.Unlock()
}

// boxIncrementalDebounceMinSec: минимальный интервал между инкрементальными записями Box config.
const boxIncrementalDebounceMinSec = 5

// maybeWriteBoxSingboxConfigIncremental: при каждом новом рабочем узле — merge config.json; restart Box только если box_singbox_incremental_restart.
// Добавлен debounce: не чаще boxIncrementalDebounceMinSec секунд между записями.
func maybeWriteBoxSingboxConfigIncremental(cfg *fileConfig, moduleDir string, lines []string) int {
	proxyN := len(proxyLinesOnly(lines))
	if proxyN < boxMinVlessLinesForWrite() {
		return 0
	}
	boxIncrementalMu.Lock()
	if proxyN <= boxLastWrittenProxies {
		boxIncrementalMu.Unlock()
		return 0
	}
	now := time.Now()
	if !boxLastWriteTime.IsZero() && now.Sub(boxLastWriteTime) < boxIncrementalDebounceMinSec*time.Second {
		boxIncrementalMu.Unlock()
		return 0
	}
	boxLastWrittenProxies = proxyN
	boxLastWriteTime = now
	boxIncrementalMu.Unlock()
	maybeWriteBoxSingboxConfig(cfg, moduleDir, lines, boxSingboxRestartOnIncremental(cfg))
	return proxyN
}

func maybeWriteBoxSingboxConfig(cfg *fileConfig, moduleDir string, lines []string, restartAfterWrite bool) {
	tpl := strings.TrimSpace(cfg.BoxSingboxTemplate)
	if tpl == "" {
		return
	}
	outPath := strings.TrimSpace(cfg.BoxSingboxOutput)
	if outPath == "" {
		outPath = "/data/adb/box/sing-box/config.json"
	}
	tplPath := resolveBoxPath(moduleDir, tpl)
	outPath = resolveBoxPath(moduleDir, outPath)
	proxyN := len(proxyLinesOnly(lines))
	minW := boxMinVlessLinesForWrite()
	if proxyN < minW {
		log.Printf("mir-tunnel box sing-box: не перезаписываю %s: proxies=%d (нужно ≥%d; прежний config.json не трогаем)", outPath, proxyN, minW)
		return
	}
	raw, _, globalTag, err := boxTplCache.get(tplPath)
	if err != nil {
		log.Printf("mir-tunnel box sing-box: шаблон %s: %v", tplPath, err)
		return
	}
	preserve := readBoxSelectorPreserve(outPath, globalTag)
	preferred := pickPreservedSelectorDefault(collectBoxProxyTags(lines), preserve)
	if preferred != "" {
		log.Printf("mir-tunnel box sing-box: сохранён выбор default=%s (было tag=%q country=%q)", preferred, preserve.Tag, preserve.Country)
	}
	merged, err := mergeBoxSingboxJSON(raw, lines, preserve)
	if err != nil {
		log.Printf("mir-tunnel box sing-box: merge: %v", err)
		return
	}
	dir := filepath.Dir(outPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("mir-tunnel box sing-box: mkdir %s: %v", dir, err)
		return
	}
	tmp := outPath + ".tmp"
	if err := os.WriteFile(tmp, merged, 0o644); err != nil {
		log.Printf("mir-tunnel box sing-box: запись %s: %v", tmp, err)
		return
	}
	if err := os.Rename(tmp, outPath); err != nil {
		_ = os.Remove(tmp)
		log.Printf("mir-tunnel box sing-box: rename → %s: %v", outPath, err)
		return
	}
	log.Printf("mir-tunnel box sing-box: записан %s (%d proxy outbound)", outPath, proxyN)
	if !restartAfterWrite {
		if boxSingboxShouldRestart(cfg) {
			log.Printf("mir-tunnel box sing-box: restart отложен до конца refresh (во время probe Box не перезапускаем)")
		}
		return
	}
	if boxSingboxShouldRestart(cfg) {
		runBoxServiceRestart(cfg)
	}
}
