package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type fileConfig struct {
	SubscriptionURLs   []string `json:"subscription_urls"`
	TargetSubnets      []string `json:"target_subnets"`
	// CIDRWhitelistPath: путь к файлу с CIDR (по одному на строку). Прокси с IP из этого списка проходят фильтр; остальные отбрасываются. Аналог target_subnets, но оптимизирован для больших списков.
	CIDRWhitelistPath string `json:"cidr_whitelist"`
	TestURLs           []string `json:"test_urls"`
	Base64Encode       bool     `json:"base64_encode"`
	XrayStartupWaitSec float64  `json:"xray_startup_wait_sec"`
	XrayTestTimeoutSec float64  `json:"xray_test_timeout_sec"`
	MaxWorkers         int `json:"max_workers"`
	// ProbeSingboxMaxParallel: одновременных процессов sing-box при проверке vless (0 = как max_workers).
	ProbeSingboxMaxParallel int `json:"probe_singbox_max_parallel"`
	RefreshIntervalSec      int `json:"refresh_interval_sec"`
	XrayLogLevel       string   `json:"xray_loglevel"`
	// SingboxConfig: path to sing-box JSON; first socks/mixed/http inbound → proxy for subscription fetch.
	// Relative paths are resolved from the directory of the parser -config file.
	SingboxConfig string `json:"singbox_config"`
	// Debug: подробные логи [debug] и по умолчанию log_file рядом с конфигом.
	Debug bool `json:"debug"`
	// LogFile: путь к файлу лога (append). Относительный — от каталога -config.
	LogFile string `json:"log_file"`
	// LogDownloadToken: если не пусто, GET /health/log?token=... обязателен.
	LogDownloadToken string `json:"log_download_token"`
	// TopOut: сколько лучших vless в /sub и Box (дефолт 35; env MIR_TUNNEL_TOP_OUT / top_out в JSON).
	TopOut int `json:"top_out"`
	// RussiaExitMax: не больше стольких прокси с exit RU (код страны ipinfo) в топе. 0 в конфиге → 2; отрицательное → 0.
	RussiaExitMax int `json:"russia_exit_max"`
	// SpeedTestURL: после успешной IP-проверки — GET на этот URL через тот же SOCKS (замер Мбит/с). Пусто = не мерить.
	SpeedTestURL string `json:"speed_test_url"`
	// SpeedTestMaxSec: лимит времени на загрузку (0 = по умолчанию 90, только если задан SpeedTestURL).
	SpeedTestMaxSec float64 `json:"speed_test_max_sec"`
	// SpeedTestMaxMiB: макс. объём чтения тела ответа в МиБ (0 = по умолчанию 12).
	SpeedTestMaxMiB float64 `json:"speed_test_max_mib"`
	// SkipExitCountryRename: false (дефолт в runtimeConfig) — /sub «cc_n_host» по exit ipinfo; true — исходные #имена из подписок.
	SkipExitCountryRename bool `json:"skip_exit_country_rename"`
	// SkipGeoIPLookup: true — не уточнять код по exit IP (все XX_1, XX_2, …); false — ipinfo при проверке + при необходимости догрузка кода.
	SkipGeoIPLookup bool `json:"skip_geoip_lookup"`
	// LocalSubscriptionURL: первым в список URL; успешные vless с неё — прогрессивный суффикс #…_old, _old1, …
	LocalSubscriptionURL string `json:"local_subscription_url"`
	// BoxSingboxTemplate: JSON sing-box (как у Box for Root /data/adb/box/sing-box/): при каждом refresh подставляются outbounds из /sub.
	// Относительный путь — от каталога модуля. Пусто = не трогать box.
	BoxSingboxTemplate string `json:"box_singbox_template"`
	// BoxSingboxOutput: куда писать итог (по умолчанию /data/adb/box/sing-box/config.json). Переопределение: env MIR_TUNNEL_BOX_SINGBOX_OUTPUT.
	BoxSingboxOutput string `json:"box_singbox_output"`
	// BoxSingboxRestart: после успешной записи конфига — box.service restart; nil = да (по умолчанию). false в JSON — не перезапускать.
	BoxSingboxRestart *bool `json:"box_singbox_restart"`
	// BoxSingboxIncrementalRestart: restart при каждом новом узле во время probe; nil/false = только запись, restart в конце refresh.
	BoxSingboxIncrementalRestart *bool `json:"box_singbox_incremental_restart"`
	// BoxSingboxServiceScript: путь к box.service. Пусто = /data/adb/box/scripts/box.service. Env: MIR_TUNNEL_BOX_SINGBOX_SERVICE_SCRIPT.
	BoxSingboxServiceScript string `json:"box_singbox_service_script"`
	// ProbeEngine: движок проверки узлов — xray (по умолчанию) или singbox; переопределение: query /refresh?probe_engine=sing-box|xray, env MIR_TUNNEL_PROBE_ENGINE.
	ProbeEngine string `json:"probe_engine"`
	// BatchProbeEnable: батч-пробинг — один sing-box с N outbound'ами + clash API delay (вместо N параллельных процессов).
	BatchProbeEnable bool `json:"batch_probe_enable"`
	// BatchProbeSize: сколько прокси в одном батче (по умолчанию 15; env MIR_TUNNEL_BATCH_PROBE_SIZE).
	BatchProbeSize int `json:"batch_probe_size"`
	// BatchProbeTimeoutMS: timeout одного батча на clash API delay endpoint (мс; по умолчанию 5000; env MIR_TUNNEL_BATCH_PROBE_TIMEOUT_MS).
	BatchProbeTimeoutMS int `json:"batch_probe_timeout_ms"`
	// SubscriptionUseTextproxy: скачивать подписки через Yandex turbopages (обход блокировок github raw и т.п.)
	// — основной способ при отсутствии UP proxy0/tun0; при UP — финальный fallback после plain/bind/SOCKS.
	SubscriptionUseTextproxy bool `json:"subscription_use_textproxy"`
	// SubscriptionTextproxyLang: язык-пара для Yandex Translate (дефолт "de-de").
	SubscriptionTextproxyLang string `json:"subscription_textproxy_lang"`

	// Ниже — настройки модуля (shell): один файл parser_subscriptions.json, см. -export-shell.
	Peer                     string `json:"peer,omitempty"`
	VKLink                   string `json:"vk_link,omitempty"`
	Listen                   string `json:"listen,omitempty"`
	VKTunnelCaptchaWaitSec   int    `json:"vk_tunnel_captcha_wait_sec,omitempty"`
	VlessThreads             int    `json:"vless_threads,omitempty"`
	ParserListen             string `json:"parser_listen,omitempty"`
	ParserRefreshURL         string `json:"parser_refresh_url,omitempty"`
	SocksHost                string `json:"socks_host,omitempty"`
	SocksPort                int    `json:"socks_port,omitempty"`
	SocksWaitSec             int    `json:"socks_wait_sec,omitempty"`
	SocksHTTPWarmupSec       int    `json:"socks_http_warmup_sec,omitempty"`
	SocksProbeURL            string `json:"socks_probe_url,omitempty"`
	SocksProbeMaxSec         int    `json:"socks_probe_max_sec,omitempty"`
	VKStartRetryMax          int    `json:"vk_start_retry_max,omitempty"`
	VKStartRetrySleepSec     int    `json:"vk_start_retry_sleep_sec,omitempty"`
	SocksVKRestartMax        int    `json:"socks_vk_restart_max,omitempty"`
	SocksFailRestartSing     int    `json:"socks_fail_restart_sing,omitempty"`
	BootInitialRefresh       int    `json:"boot_initial_refresh,omitempty"`
	BootInitialRefreshDelaySec int  `json:"boot_initial_refresh_delay_sec,omitempty"`
	BootStartVK              int    `json:"boot_start_vk,omitempty"`
	ActionMenuVolSec         int    `json:"action_menu_vol_sec,omitempty"`
	WifiPrefix               string `json:"wifi_prefix,omitempty"`
	NotifyEnable             int    `json:"notify_enable,omitempty"`
	// BalanceEnable: фоновый выбор узла с минимальной задержкой в clash_api selector (Box).
	BalanceEnable            int    `json:"balance_enable,omitempty"`
	BalanceIntervalSec       int    `json:"balance_interval_sec,omitempty"`
	ClashAPIAddr             string `json:"clash_api_addr,omitempty"`
	ClashAPISecret           string `json:"clash_api_secret,omitempty"`
	BalanceGroup             string `json:"balance_group,omitempty"`
	BalanceProbeURL          string `json:"balance_probe_url,omitempty"`
	BalanceProbeTimeoutMS    int    `json:"balance_probe_timeout_ms,omitempty"`
	// EnabledModes: sub — HTTP /sub; conf_file — запись Box sing-box config. Пусто = оба.
	EnabledModes flexStringList `json:"enabled_modes,omitempty"`

	modeSub      bool
	modeConfFile bool
}

// Плейсхолдеры в теле /sub (строки-комментарии для клиентов подписок).
const (
	subCommentParsing = "# идёт парсинг!"
	subCommentZero    = "# ноль конфигов"
)

func linesHaveVless(lines []string) bool {
	for _, ln := range lines {
		if isProxyLine(ln) {
			return true
		}
	}
	return false
}

func (c *fileConfig) defaults() {
	if len(c.TestURLs) == 0 {
		c.TestURLs = []string{"https://ipinfo.io/json"}
	}
	// Слишком короткие таймауты (раньше во вшитом runtime было 2s) → все xray-пробы падают, в /sub «# ноль конфигов».
	if c.XrayStartupWaitSec <= 0 {
		c.XrayStartupWaitSec = 8
	} else if c.XrayStartupWaitSec < 4 {
		c.XrayStartupWaitSec = 4
	}
	if c.XrayTestTimeoutSec <= 0 {
		c.XrayTestTimeoutSec = 25
	} else if c.XrayTestTimeoutSec < 12 {
		c.XrayTestTimeoutSec = 12
	}
	if c.MaxWorkers <= 0 {
		c.MaxWorkers = 16
	}
	// RefreshIntervalSec: 0 = только стартовый refresh и POST /refresh (без внутреннего тикера).
	if c.RefreshIntervalSec < 0 {
		c.RefreshIntervalSec = 0
	}
	if c.XrayLogLevel == "" {
		c.XrayLogLevel = "warning"
	}
	if c.BatchProbeSize <= 0 {
		c.BatchProbeSize = 15
	}
	if c.BatchProbeTimeoutMS <= 0 {
		c.BatchProbeTimeoutMS = 5000
	}
	if c.TopOut <= 0 {
		c.TopOut = 35
	}
	if c.RussiaExitMax == 0 {
		c.RussiaExitMax = 2
	} else if c.RussiaExitMax < 0 {
		c.RussiaExitMax = 0
	}
	if strings.TrimSpace(c.SpeedTestURL) != "" {
		if c.SpeedTestMaxSec <= 0 {
			c.SpeedTestMaxSec = 90
		}
		if c.SpeedTestMaxMiB <= 0 {
			c.SpeedTestMaxMiB = 12
		}
	}
	c.resolveEnabledModes()
}

type appState struct {
	mu              sync.RWMutex
	lines           []string
	lastErr         string
	updated         time.Time
	lastRawVless    int // строк vless:// из подписок до фильтра подсетей
	lastCandidates int // сколько ушло в probe
	lastPassedProbe int // сколько прошло проверку до отбора top (может быть > len(lines))
	cachedSnap      *snap

	// Живой прогресс текущего refresh (прозрачность для UI /refresh/status).
	// refreshGen — поколение: обновления от отменённого (старого) refresh игнорируются.
	refreshGen   uint64
	phase        string // idle | fetch | probe | write
	fetchTried   int
	fetchTotal   int
	fetchOK      int
	probeTotal   int
	probeTested  int
	probePassed  int
}

// liveProgress — срез живого прогресса (без кэша, читается напрямую под мьютексом).
type liveProgress struct {
	Phase       string
	FetchTried  int
	FetchTotal  int
	FetchOK     int
	ProbeTotal  int
	ProbeTested int
	ProbePassed int
}

// beginRefresh: начало нового refresh, возвращает поколение (токен).
// Все последующие обновления прогресса применяются только если gen совпадает
// с текущим поколением — так старый отменённый refresh не затирает прогресс нового.
func (s *appState) beginRefresh() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshGen++
	s.phase = "fetch"
	s.fetchTried, s.fetchTotal, s.fetchOK = 0, 0, 0
	s.probeTotal, s.probeTested, s.probePassed = 0, 0, 0
	return s.refreshGen
}

func (s *appState) setPhase(gen uint64, phase string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if gen == s.refreshGen {
		s.phase = phase
	}
}

func (s *appState) setFetchProgress(gen uint64, tried, total, okN int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if gen == s.refreshGen {
		s.fetchTried, s.fetchTotal, s.fetchOK = tried, total, okN
	}
}

func (s *appState) setProbeTotal(gen uint64, total int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if gen == s.refreshGen {
		s.probeTotal, s.probeTested, s.probePassed = total, 0, 0
	}
}

func (s *appState) incProbeTested(gen uint64, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if gen == s.refreshGen {
		s.probeTested++
		if ok {
			s.probePassed++
		}
	}
}

func (s *appState) progressSnapshot() liveProgress {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return liveProgress{
		Phase:       s.phase,
		FetchTried:  s.fetchTried,
		FetchTotal:  s.fetchTotal,
		FetchOK:     s.fetchOK,
		ProbeTotal:  s.probeTotal,
		ProbeTested: s.probeTested,
		ProbePassed: s.probePassed,
	}
}

func (s *appState) set(lines []string, err string, rawVless, candidates, passed int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lines = append([]string(nil), lines...)
	s.setStatsLocked(err, rawVless, candidates, passed)
	s.cachedSnap = nil
}

// setStats: только счётчики/ошибка (режим conf_file без sub).
func (s *appState) setStats(err string, rawVless, candidates, passed int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setStatsLocked(err, rawVless, candidates, passed)
	s.cachedSnap = nil
}

func (s *appState) setStatsLocked(err string, rawVless, candidates, passed int) {
	s.lastErr = err
	s.updated = time.Now()
	s.lastRawVless = rawVless
	s.lastCandidates = candidates
	s.lastPassedProbe = passed
}

type snap struct {
	Lines          []string
	LastErr        string
	Updated        time.Time
	LastRawVless   int
	LastCandidates int
	LastPassedProbe int
}

func (s *appState) snapshot() snap {
	s.mu.RLock()
	if s.cachedSnap != nil {
		out := *s.cachedSnap
		s.mu.RUnlock()
		return out
	}
	s.mu.RUnlock()

	s.mu.Lock()
	if s.cachedSnap != nil {
		out := *s.cachedSnap
		s.mu.Unlock()
		return out
	}
	cached := &snap{
		Lines:          append([]string(nil), s.lines...),
		LastErr:        s.lastErr,
		Updated:        s.updated,
		LastRawVless:   s.lastRawVless,
		LastCandidates: s.lastCandidates,
		LastPassedProbe: s.lastPassedProbe,
	}
	s.cachedSnap = cached
	out := *cached
	s.mu.Unlock()
	return out
}

func computeDedupeKey(v *Vless) string {
	p := parseQuery(v.Params)
	sni := strings.TrimSpace(p["sni"])
	sc := strings.TrimSpace(v.Scheme)
	if sc == "" {
		sc = schemeVless
	}
	return sc + "|" + strings.ToLower(v.Host) + ":" + v.Port + ":" + sni
}

func dedupeKey(v *Vless) string {
	if v.dedupeKeyCache != "" {
		return v.dedupeKeyCache
	}
	return computeDedupeKey(v)
}

func describeNoCandidates(fetchOK, vlessLines, parsedOK, skippedNoDNS, skippedSubnet, urlsTried int, subnetsOn bool) string {
	if urlsTried == 0 {
		return "no non-empty subscription_urls in config"
	}
	if fetchOK == 0 && urlsTried > 0 {
		return "every subscription URL returned empty (HTTP errors, DNS, timeouts ignored); check proxy or lists"
	}
	if vlessLines == 0 {
		return "subscriptions fetched but no vless:// / hy2:// / trojan:// lines (plain or base64 body)?"
	}
	if parsedOK == 0 {
		return "proxy URI lines present but none parsed (malformed URLs?)"
	}
	if subnetsOn && skippedNoDNS > 0 && parsedOK == skippedNoDNS {
		return "all vless hosts failed DNS resolve on device (target_subnets on); fix DNS or disable target_subnets for test"
	}
	if subnetsOn && skippedSubnet > 0 && skippedNoDNS+skippedSubnet == parsedOK {
		return "all resolved IPs outside target_subnets; lists on phone differ from PC or DNS returns other IPs"
	}
	if subnetsOn && (skippedNoDNS > 0 || skippedSubnet > 0) {
		return fmt.Sprintf("0 after filter: vless_lines=%d parsed=%d dns_miss=%d subnet_out=%d (target_subnets)",
			vlessLines, parsedOK, skippedNoDNS, skippedSubnet)
	}
	return fmt.Sprintf("0 candidates after dedupe: vless_lines=%d parsed=%d", vlessLines, parsedOK)
}

// refreshCoord: один активный refresh; новый запрос отменяет предыдущий (не очередь).
var refreshCoord refreshCoordinator

// refreshCfgForMode: query mode=url|full для /refresh; пусто = как в вшитом runtimeConfig.
func refreshCfgForMode(base fileConfig, mode string) fileConfig {
	base.defaults()
	m := strings.ToLower(strings.TrimSpace(mode))
	if m == "" {
		return base
	}
	if m == "url" {
		out := base
		out.SpeedTestURL = ""
		out.SpeedTestMaxSec = 0
		out.SpeedTestMaxMiB = 0
		out.TestURLs = []string{"https://ipinfo.io/json"}
		return out
	}
	if m == "full" {
		out := base
		out.TestURLs = []string{"https://ipinfo.io/json"}
		out.SpeedTestURL = "http://cachefly.cachefly.net/10mb.test"
		out.SpeedTestMaxSec = 90
		out.SpeedTestMaxMiB = 12
		return out
	}
	return base
}

// countVlessLines: строки vless/hy2/trojan в выдаче /sub (без комментариев).
func countVlessLines(lines []string) int {
	return countProxyLines(lines)
}

// probeLocalSubscriptionEarly: локальная /sub до основного цикла; кэш успешных узлов.
func probeLocalSubscriptionEarly(ctx context.Context, moduleDir string, client *http.Client, cfg *fileConfig, xrayPath, singboxBin, bindIface string, startup, testTO time.Duration, localURL string, cidrWL *cidrWhitelist) map[string]scoredLine {
	out := make(map[string]scoredLine)
	localURL = strings.TrimSpace(localURL)
	if localURL == "" {
		return out
	}
	body := fetchBody(ctx, client, localURL)
	if len(body) == 0 {
		debugf("local sub early: пустой ответ %s", localURL)
		return out
	}
	var parsedLocal []*Vless
	for _, ln := range extractVlessLines(body) {
		v := parseProxyURI(ln)
		if v == nil {
			continue
		}
		v.Line = ln
		v.FromLocal = true
		parsedLocal = append(parsedLocal, v)
	}
	resolveHostsForSubnetFilter(ctx, moduleDir, cfg, parsedLocal)
	var toTest []*Vless
	seenK := make(map[string]struct{})
	for _, v := range parsedLocal {
		if len(cfg.TargetSubnets) > 0 || cidrWL != nil {
			v.IP = globalDNS.get(v.Host)
			if v.IP == "" {
				continue
			}
			passed := passedSubnetFilter(v, cfg.TargetSubnets, cidrWL)
			if !passed {
				continue
			}
		}
		k := dedupeKey(v)
		if _, dup := seenK[k]; dup {
			continue
		}
		seenK[k] = struct{}{}
		toTest = append(toTest, v)
	}
	testExtra := speedTestExtraTimeout(cfg)
	workers := cfg.MaxWorkers
	if workers > len(toTest) {
		workers = len(toTest)
	}
	if workers < 1 {
		workers = 1
	}
	if probeUsesSingbox(cfg) {
		cap := probeSingboxMaxParallel(cfg)
		if workers > cap {
			workers = cap
		}
	}
	type probeJob struct {
		v *Vless
	}
	jobs := make(chan probeJob, workers*2)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				select {
				case <-ctx.Done():
					return
				default:
				}
				tctx, cancel := context.WithTimeout(ctx, startup+testTO+2*time.Second+testExtra)
				res := runProbeVless(tctx, cfg, xrayPath, singboxBin, j.v, startup, testTO, bindIface)
				cancel()
				if !res.OK {
					debugf("local sub early: FAIL %s:%s — %s", j.v.Host, j.v.Port, res.Why)
					continue
				}
				debugf("local sub early: OK %s:%s", j.v.Host, j.v.Port)
				mu.Lock()
				out[dedupeKey(j.v)] = scoredLine{line: j.v.Line, ms: res.MS, mbps: res.Mbps, exitIP: res.ExitIP, country: res.Country, countryCode: res.CountryCode, fromLocal: true}
				mu.Unlock()
			}
		}()
	}
	for _, v := range toTest {
		select {
		case <-ctx.Done():
			break
		case jobs <- probeJob{v: v}:
		}
	}
	close(jobs)
	wg.Wait()
	return out
}

// probeHumanLabel: подпись для уведомлений (фактический движок — runProbeVless).
func probeHumanLabel(cfg *fileConfig) string {
	if probeUsesSingbox(cfg) {
		return "sing-box"
	}
	return "Xray"
}

// speedTestExtraTimeout: дополнительный timeout для speed test (0 если speed_test_url пуст).
func speedTestExtraTimeout(cfg *fileConfig) time.Duration {
	if strings.TrimSpace(cfg.SpeedTestURL) == "" {
		return 0
	}
	sec := cfg.SpeedTestMaxSec
	if sec <= 0 {
		sec = 90
	}
	return time.Duration(sec * float64(time.Second))
}

// passedSubnetFilter: true если vless прошёл фильтр подсетей (target_subnets / cidr_whitelist).
func passedSubnetFilter(v *Vless, targetSubnets []string, cidrWL *cidrWhitelist) bool {
	if len(targetSubnets) > 0 && ipInSubnets(v.IP, targetSubnets) {
		return true
	}
	if cidrWL != nil && cidrWL.containsIPString(v.IP) {
		return true
	}
	return false
}

func refresh(ctx context.Context, moduleDir string, base *fileConfig, proxyURL, xrayPath, singboxBin string, st *appState, mode, probeQuery string) {
	_ = base
	gen := st.beginRefresh() // токен поколения: прогресс старого refresh не затирает новый
	defer st.setPhase(gen, "idle")
	globalGeoCache.reset()
	cfg := refreshCfgForMode(loadUserConfig(moduleDir), mode)
	applyTargetSubnetsFromEnv(&cfg)
	applyCIDRWhitelistPathFromEnv(&cfg)
	applyTopOutFromEnv(&cfg)
	applyLocalSubscriptionURLFromEnv(&cfg)
	mergeLocalSubscriptionFirst(&cfg)
	applyBoxSingboxPathsFromEnv(&cfg)
	applyDefaultBoxSingboxIfTemplatePresent(moduleDir, &cfg)
	cfg.defaults()
	applyProbeEngineForRefresh(&cfg, probeQuery, moduleDir)
	applyBatchProbeFromEnv(&cfg)
	tunIfaces := listSubscriptionTunIfaces()
	if strings.TrimSpace(moduleDir) != "" {
		_ = os.Setenv("MIR_TUNNEL_MODULE_DIR", moduleDir)
	}
	bindIface := readBindIfaceForFetch(moduleDir)
	subFetchLabel := subscriptionFetchLabel(tunIfaces)
	debugf("refresh start mode=%q probe=%q proxy=%q xray=%q singbox_bin=%q bindIface=%q sub_fetch=%q tun=%v testURLs=%v speedURL=%q subnets=%d cidr_whitelist=%q local_sub=%q urls=%d",
		mode, cfg.ProbeEngine, proxyURL, xrayPath, singboxBin, bindIface, subFetchLabel, tunIfaces, cfg.TestURLs, cfg.SpeedTestURL, len(cfg.TargetSubnets), cfg.CIDRWhitelistPath, cfg.LocalSubscriptionURL, len(cfg.SubscriptionURLs))
	log.Printf("mir-tunnel: %s", subFetchLabel)
	vpnUp := len(tunIfaces) > 0
	subFetchBind := bindIface
	subFetchProxy := proxyURL
	if vpnUp {
		subFetchBind = ""
		subFetchProxy = "" // при proxy0/tun0 не лезем в SOCKS :1180 — иначе ложный fallback и лишний VK
		debugf("subscription fetch: VPN UP — plain HTTP как curl, без bind и без SOCKS")
	}
	legacyClient, err := newHTTPClient(subFetchProxy, subscriptionFetchTimeout, subFetchBind)
	if err != nil {
		refreshUpdateSub(st, &cfg, []string{subCommentZero}, err.Error(), 0, 0, 0)
		return
	}
	var plainClient *http.Client
	var bindFallbackClient *http.Client
	if vpnUp {
		plainClient, err = buildPlainSubscriptionClient(subscriptionFetchTimeout)
		if err != nil {
			debugf("subscription plain client: %v", err)
		}
		// Whitelist Box: github/vercel часто не ходят через TUN — повтор на .outbound_iface (ccmni/wlan).
		if bi := strings.TrimSpace(bindIface); bi != "" {
			bindFallbackClient, err = newHTTPClient("", subscriptionFetchTimeout, bi)
			if err != nil {
				debugf("subscription bind fallback client: %v", err)
				bindFallbackClient = nil
			} else {
				debugf("subscription fetch: VPN UP — fallback на bind %s если plain-http пусто", bi)
			}
		}
	}
	refreshUpdateSub(st, &cfg, []string{subCommentParsing}, "", 0, 0, 0)
	if cfg.outputModeConfFile() {
		resetBoxIncrementalWrite()
	}
	startup := time.Duration(cfg.XrayStartupWaitSec * float64(time.Second))
	testTO := time.Duration(cfg.XrayTestTimeoutSec * float64(time.Second))

	localNorm := normSubscriptionURL(cfg.LocalSubscriptionURL)
	subURLs := make([]string, 0, len(cfg.SubscriptionURLs))
	for _, u := range cfg.SubscriptionURLs {
		u = strings.TrimSpace(u)
		if u != "" {
			subURLs = append(subURLs, u)
		}
	}
	urlsTotal := len(subURLs)
	md := strings.TrimSpace(moduleDir)

	var cidrWL *cidrWhitelist
	if strings.TrimSpace(cfg.CIDRWhitelistPath) != "" {
		wlPath := resolveBoxPath(md, cfg.CIDRWhitelistPath)
		if wl, err := loadCIDRWhitelist(wlPath); err != nil {
			log.Printf("mir-tunnel: cidr whitelist: %v", err)
		} else {
			cidrWL = wl
			log.Printf("mir-tunnel: cidr whitelist: %d ranges from %s", wl.len(), wlPath)
		}
	}

	earlyLocalOK := make(map[string]scoredLine)
	if strings.TrimSpace(moduleDir) != "" && strings.TrimSpace(cfg.LocalSubscriptionURL) != "" {
		debugf("local sub early: probe %s", cfg.LocalSubscriptionURL)
		earlyLocalOK = probeLocalSubscriptionEarly(ctx, moduleDir, legacyClient, &cfg, xrayPath, singboxBin, bindIface, startup, testTO, cfg.LocalSubscriptionURL, cidrWL)
	}
	if md != "" && urlsTotal > 0 {
		runModuleNotifyUser(md, fmt.Sprintf("Загрузка подписок: %d URL (%s)…", urlsTotal, subFetchLabel))
	}
	fetchWorkers := subscriptionFetchParallelism(cfg.MaxWorkers)
	debugf("subscription fetch: parallel=%d timeout=%s urls=%d", fetchWorkers, subscriptionFetchTimeout, urlsTotal)
	var onFetchProgress func(int, int, int, int)
	if md != "" {
		onFetchProgress = func(tried, total, okN, lines int) {
			st.setFetchProgress(gen, tried, total, okN)
			if okN > 0 {
				runModuleNotifyUser(md, fmt.Sprintf("Подписки: %d/%d URL (%d OK), строк %d", tried, total, okN, lines))
			} else {
				runModuleNotifyUser(md, fmt.Sprintf("Подписки: %d/%d URL, строк %d", tried, total, lines))
			}
		}
	}
	fetched, fetchOK, urlsTried := fetchAllSubscriptionURLs(
		ctx, subURLs, localNorm, plainClient, legacyClient, bindFallbackClient, subFetchProxy,
		fetchWorkers, onFetchProgress,
		cfg.SubscriptionUseTextproxy, cfg.SubscriptionTextproxyLang, bindIface,
	)
	st.setFetchProgress(gen, urlsTried, urlsTotal, fetchOK)
	if err := ctx.Err(); err != nil {
		return
	}
	all := make([]struct {
		line      string
		fromLocal bool
	}, len(fetched))
	for i, it := range fetched {
		all[i].line = it.line
		all[i].fromLocal = it.fromLocal
	}

	parsedOK := 0
	skippedNoDNS := 0
	skippedSubnet := 0
	var parsed []*Vless
	for _, item := range all {
		v := parseProxyURI(item.line)
		if v == nil {
			continue
		}
		parsedOK++
		v.FromLocal = item.fromLocal
		parsed = append(parsed, v)
	}
	if err := ctx.Err(); err != nil {
		return
	}
	resolveHostsForSubnetFilter(ctx, md, &cfg, parsed)
	subnetsOn := len(cfg.TargetSubnets) > 0 || cidrWL != nil
	seen := make(map[string]struct{})
	var candidates []*Vless
	for _, v := range parsed {
		if subnetsOn {
			v.IP = globalDNS.get(v.Host)
			if v.IP == "" {
				skippedNoDNS++
				continue
			}
			if !passedSubnetFilter(v, cfg.TargetSubnets, cidrWL) {
				skippedSubnet++
				continue
			}
		}
		k := dedupeKey(v)
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		candidates = append(candidates, v)
	}

	if len(candidates) == 0 {
		msg := describeNoCandidates(fetchOK, len(all), parsedOK, skippedNoDNS, skippedSubnet, urlsTried, subnetsOn)
		debugf("no candidates: %s (fetch_nonempty=%d vless_total=%d parsed=%d dns_skip=%d subnet_skip=%d cidr_wl=%v)", msg, fetchOK, len(all), parsedOK, skippedNoDNS, skippedSubnet, cidrWL != nil)
		refreshUpdateSub(st, &cfg, []string{subCommentZero}, msg, len(all), 0, 0)
		return
	}
	rawVlessTotal := len(all)
	boxPausedForProbe := false
	if vpnUp && strings.TrimSpace(bindIface) != "" {
		if probePauseBoxForClearnet(&cfg) {
			boxPausedForProbe = true
			log.Printf("mir-tunnel probe: Box остановлен — проверка узлов через clearnet (%s), без proxy0/TUN", bindIface)
		}
	}
	if !boxPausedForProbe {
		capProbeSingboxParallelWhenVPN(&cfg, vpnUp)
	} else {
		debugf("probe: Box pause OK — sing-box parallel без лимита VPN (%d)", probeSingboxMaxParallel(&cfg))
	}
	if probeUsesSingbox(&cfg) {
		resetSingboxProbeSem(probeSingboxMaxParallel(&cfg))
	}
	workers := cfg.MaxWorkers
	if workers > len(candidates) {
		workers = len(candidates)
	}
	workers = capProbeWorkersForEngine(&cfg, workers)
	if probeUsesSingbox(&cfg) {
		debugf("candidates for probe=singbox n=%d workers=%d singbox_parallel=%d (max_workers=%d probe_singbox_max_parallel=%d)",
			len(candidates), workers, probeSingboxMaxParallel(&cfg), cfg.MaxWorkers, cfg.ProbeSingboxMaxParallel)
	} else {
		debugf("candidates for probe=%s n=%d workers=%d", cfg.ProbeEngine, len(candidates), workers)
	}
	totalXray := len(candidates)
	st.setPhase(gen, "probe")
	st.setProbeTotal(gen, totalXray)
	var atomicTested, atomicOK atomic.Int32

	// ─── Batch probe path: один sing-box + clash API delay ────────────────────
	useBatch := cfg.BatchProbeEnable && probeUsesSingbox(&cfg)
	if useBatch {
		batchSize := cfg.BatchProbeSize
		if batchSize <= 0 {
			batchSize = 15
		}
		debugf("batch probe: enabled, size=%d, timeout=%dms, candidates=%d", batchSize, cfg.BatchProbeTimeoutMS, len(candidates))
		if strings.TrimSpace(moduleDir) != "" {
			runModuleNotifyUser(moduleDir, fmt.Sprintf("batch sing-box: проверка %d серверов (батчи по %d)…", totalXray, batchSize))
		}

		var passed []scoredLine
		subUpdateDebounce := 8 * time.Second
		var subUpdateMu sync.Mutex
		var subUpdateLast time.Time

		for batchIdx := 0; batchIdx < len(candidates); batchIdx += batchSize {
			if ctx.Err() != nil {
				break
			}
			end := batchIdx + batchSize
			if end > len(candidates) {
				end = len(candidates)
			}
			batch := candidates[batchIdx:end]
			results := testBatchViaSingbox(ctx, singboxBin, batch, &cfg, bindIface)

			for i, res := range results {
				v := batch[i]
			if res.OK {
				passed = append(passed, scoredLine{line: v.Line, ms: res.MS, mbps: res.Mbps, exitIP: res.ExitIP, country: res.Country, countryCode: res.CountryCode, fromLocal: v.FromLocal})
					n := len(passed)
					pc := make([]scoredLine, n)
					copy(pc, passed)

					ictx, icancel := context.WithTimeout(ctx, renameGeoTimeout(n))
					incr := RenderSubscriptionLinesFromCandidates(ictx, pc, cfg.TopOut, cfg.RussiaExitMax, bindIface, cfg.SkipExitCountryRename, cfg.SkipGeoIPLookup)
					icancel()

					subUpdateMu.Lock()
					now := time.Now()
					shouldUpdate := subUpdateLast.IsZero() || now.Sub(subUpdateLast) >= subUpdateDebounce
					if shouldUpdate {
						subUpdateLast = now
					}
					subUpdateMu.Unlock()
					if shouldUpdate {
						refreshUpdateSub(st, &cfg, incr, "", rawVlessTotal, totalXray, len(passed))
					}
					if cfg.outputModeConfFile() {
						if pn := maybeWriteBoxSingboxConfigIncremental(&cfg, moduleDir, incr); pn > 0 && strings.TrimSpace(moduleDir) != "" {
							runModuleNotifyUser(moduleDir, fmt.Sprintf("Box: %d узл. записан в config (restart в конце)", pn))
						}
					}
					atomicOK.Add(1)
					debugf("batch probe OK %s:%s %.0fms exitIP=%s", v.Host, v.Port, res.MS, res.ExitIP)
				} else {
					debugf("batch probe FAIL %s:%s — %s", v.Host, v.Port, res.Why)
				}
				atomicTested.Add(1)
				st.incProbeTested(gen, res.OK)
			}
		}

		if strings.TrimSpace(moduleDir) != "" {
			runModuleNotifyUser(moduleDir, fmt.Sprintf("batch sing-box: завершено %d/%d, успешно %d", atomicTested.Load(), totalXray, atomicOK.Load()))
		}
		st.setPhase(gen, "write")
		if err := ctx.Err(); err != nil {
			return
		}

		if len(passed) == 0 {
			debugf("batch probe: none of %d candidates passed, falling back to regular probe", len(candidates))
			if strings.TrimSpace(moduleDir) != "" {
				runModuleNotifyUser(moduleDir, fmt.Sprintf("batch sing-box: 0/%d прошли, fallback на %s…", len(candidates), probeHumanLabel(&cfg)))
			}
			// Fall through to regular non-batch probing below.
		} else {
			subCtx, subCancel := context.WithTimeout(ctx, renameGeoTimeout(len(passed)))
			_, finalLines, _ := pickSortAndRenameAll(subCtx, passed, cfg.TopOut, cfg.RussiaExitMax, bindIface, cfg.SkipExitCountryRename, cfg.SkipGeoIPLookup)
			subCancel()
			refreshUpdateSub(st, &cfg, finalLines, "", len(all), len(candidates), len(passed))
			if cfg.outputModeConfFile() {
				maybeWriteBoxSingboxConfig(&cfg, moduleDir, finalLines, true)
			}
			log.Printf("refresh ok: modes=sub:%v conf_file:%v probe_engine=%s(batch) passed=%d/%d sub_vless=%d top_out=%d",
				cfg.outputModeSub(), cfg.outputModeConfFile(), cfg.ProbeEngine,
				len(passed), len(candidates), len(finalLines), cfg.TopOut)
			debugf("refresh done batch sub_vless=%d top_out=%d", len(finalLines), cfg.TopOut)
			return
		}
	}
	// ─── End batch probe path ──────────────────────────────────────────────────

	jobs := make(chan *Vless)
	var wg sync.WaitGroup
	var outMu sync.Mutex
	var passed []scoredLine
	subUpdateDebounce := 8 * time.Second
	var subUpdateMu sync.Mutex
	var subUpdateLast time.Time

	progDone := make(chan struct{})
	if strings.TrimSpace(moduleDir) != "" {
		_pl := probeHumanLabel(&cfg)
		go func() {
			runModuleNotifyUser(moduleDir, fmt.Sprintf("%s: проверка %d серверов (%d потоков)…", _pl, totalXray, workers))
			t := time.NewTicker(8 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-progDone:
					return
				case <-t.C:
					te := atomicTested.Load()
					ps := atomicOK.Load()
					runModuleNotifyUser(moduleDir, fmt.Sprintf("%s: %d/%d проверено, успешно %d", _pl, te, totalXray, ps))
				}
			}
		}()
	}

	worker := func() {
		defer wg.Done()
		for v := range jobs {
			select {
			case <-ctx.Done():
				return
			default:
			}
			testExtra := speedTestExtraTimeout(&cfg)
			k := dedupeKey(v)
			var res probeResult
			if v.FromLocal {
				if sl, ok := earlyLocalOK[k]; ok {
					res = probeResult{OK: true, MS: sl.ms, Mbps: sl.mbps, ExitIP: sl.exitIP, Country: sl.country, CountryCode: sl.countryCode}
				} else {
					tctx, cancel := context.WithTimeout(ctx, startup+testTO+2*time.Second+testExtra)
					res = runProbeVless(tctx, &cfg, xrayPath, singboxBin, v, startup, testTO, bindIface)
					cancel()
				}
			} else {
				tctx, cancel := context.WithTimeout(ctx, startup+testTO+2*time.Second+testExtra)
				res = runProbeVless(tctx, &cfg, xrayPath, singboxBin, v, startup, testTO, bindIface)
				cancel()
			}
			if res.OK {
				outMu.Lock()
				passed = append(passed, scoredLine{line: v.Line, ms: res.MS, mbps: res.Mbps, exitIP: res.ExitIP, country: res.Country, countryCode: res.CountryCode, fromLocal: v.FromLocal})
				n := len(passed)
				pc := make([]scoredLine, n)
				copy(pc, passed)
				outMu.Unlock()

				ictx, icancel := context.WithTimeout(ctx, renameGeoTimeout(n))
				incr := RenderSubscriptionLinesFromCandidates(ictx, pc, cfg.TopOut, cfg.RussiaExitMax, bindIface, cfg.SkipExitCountryRename, cfg.SkipGeoIPLookup)
				icancel()

				subUpdateMu.Lock()
				now := time.Now()
				shouldUpdate := subUpdateLast.IsZero() || now.Sub(subUpdateLast) >= subUpdateDebounce
				if shouldUpdate {
					subUpdateLast = now
				}
				subUpdateMu.Unlock()
				if shouldUpdate {
					refreshUpdateSub(st, &cfg, incr, "", rawVlessTotal, totalXray, len(passed))
				}
				if cfg.outputModeConfFile() {
					if pn := maybeWriteBoxSingboxConfigIncremental(&cfg, moduleDir, incr); pn > 0 && strings.TrimSpace(moduleDir) != "" {
						if boxSingboxRestartOnIncremental(&cfg) {
							runModuleNotifyUser(moduleDir, fmt.Sprintf("Box: %d узл. — config обновлён, перезапуск…", pn))
						} else {
							runModuleNotifyUser(moduleDir, fmt.Sprintf("Box: %d узл. записан в config (restart в конце)", pn))
						}
					}
				}
				atomicOK.Add(1)
				debugf("probe OK %s:%s %.0fms %.2fMbps exitIP=%s country=%q", v.Host, v.Port, res.MS, res.Mbps, res.ExitIP, res.Country)
			} else {
				debugf("probe FAIL %s:%s — %s", v.Host, v.Port, res.Why)
			}
			atomicTested.Add(1)
			st.incProbeTested(gen, res.OK)
		}
	}

	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go worker()
	}
	for _, v := range candidates {
		if ctx.Err() != nil {
			break
		}
		jobs <- v
	}
	close(jobs)
	wg.Wait()
	if strings.TrimSpace(moduleDir) != "" {
		close(progDone)
	}
	st.setPhase(gen, "write")
	if err := ctx.Err(); err != nil {
		return
	}
	if strings.TrimSpace(moduleDir) != "" {
		runModuleNotifyUser(moduleDir, fmt.Sprintf("%s: завершено %d/%d, успешно %d", probeHumanLabel(&cfg), atomicTested.Load(), totalXray, atomicOK.Load()))
	}

	if len(passed) == 0 {
		_nop := fmt.Sprintf("%s: no working proxies", probeHumanLabel(&cfg))
		logProbeFailureSample(&cfg, candidates, bindIface, xrayPath, singboxBin, startup, testTO, 5)
		debugf("probe: none of %d candidates passed (%s)", len(candidates), probeHumanLabel(&cfg))
		refreshUpdateSub(st, &cfg, []string{subCommentZero}, _nop, len(all), len(candidates), 0)
		return
	}
	subCtx, subCancel := context.WithTimeout(ctx, renameGeoTimeout(len(passed)))
	_, finalLines, _ := pickSortAndRenameAll(subCtx, passed, cfg.TopOut, cfg.RussiaExitMax, bindIface, cfg.SkipExitCountryRename, cfg.SkipGeoIPLookup)
	subCancel()
	refreshUpdateSub(st, &cfg, finalLines, "", len(all), len(candidates), len(passed))
	if cfg.outputModeConfFile() {
		maybeWriteBoxSingboxConfig(&cfg, moduleDir, finalLines, true)
	}
	log.Printf("refresh ok: modes=sub:%v conf_file:%v probe_engine=%s passed=%d/%d sub_vless=%d top_out=%d rename_country=%v",
		cfg.outputModeSub(), cfg.outputModeConfFile(), cfg.ProbeEngine,
		len(passed), len(candidates), len(finalLines), cfg.TopOut, !cfg.SkipExitCountryRename)
	debugf("refresh done sub_vless=%d top_out=%d", len(finalLines), cfg.TopOut)
}

// resolveModuleDir: «.» и относительные пути → абсолют от текущей рабочей директории процесса.
func resolveModuleDir(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		s = "."
	}
	if filepath.IsAbs(s) {
		return filepath.Clean(s)
	}
	abs, err := filepath.Abs(s)
	if err != nil {
		return filepath.Clean(s)
	}
	return filepath.Clean(abs)
}

// defaultXrayPath: Linux — xray из PATH; Android — часто /system/bin/xray (модуль).
func defaultXrayPath() string {
	if p := strings.TrimSpace(os.Getenv("XRAY_PATH")); p != "" {
		return p
	}
	if p, err := exec.LookPath("xray"); err == nil {
		return p
	}
	if fi, err := os.Stat("/system/bin/xray"); err == nil && !fi.IsDir() {
		return "/system/bin/xray"
	}
	return "xray"
}

func main() {
	moduleDir := flag.String("module", DefaultModuleDir, `каталог данных: config.json, parser_subscriptions.json (по умолчанию "." = cwd; на Android — путь модуля Magisk)`)
	singboxFlag := flag.String("singbox", "", "override path to sing-box config.json (default: <module>/config.json)")
	proxyFlag := flag.String("proxy", "", "force fetch proxy; overrides sing-box-derived socks")
	xrayFlag := flag.String("xray", "", `xray binary (по умолчанию: $XRAY_PATH, иначе из PATH, иначе /system/bin/xray, иначе имя "xray")`)
	probeSingboxBinFlag := flag.String("probe-singbox-bin", "", "sing-box binary for probe_engine=singbox (default: <module>/system/bin/sing-box, PATH, /system/bin/sing-box)")
	listen := flag.String("listen", "0.0.0.0:8080", "HTTP listen for /sub /health /refresh")
	once := flag.Bool("once", false, "fetch+test once and exit (exit 1 if none ok)")
	debugFlag := flag.Bool("debug", false, "verbose [debug] logs")
	logFileFlag := flag.String("log", "", "override log file path (default <module>/proxy_parser_raw.log)")
	httpGetURL := flag.String("http-get", "", "GET one URL over direct TLS (bind iface from module); requires -http-output; then exit (for github_update.sh)")
	httpGetOut := flag.String("http-output", "", "path to write body (use with -http-get)")
	exportShell := flag.Bool("export-shell", false, "print shell assignments from parser_subscriptions.json and exit")
	ipcFlag := flag.Bool("ipc", false, "start IPC server on Unix socket (for Python bridge)")
	ipcSocket := flag.String("ipc-socket", "", "override IPC socket path (default: /tmp/proxy_parser_raw.sock)")
	flag.Parse()

	modPath := resolveModuleDir(*moduleDir)
	if *exportShell {
		exportShellConfig(modPath)
		return
	}
	if *ipcFlag {
		sockPath := strings.TrimSpace(*ipcSocket)
		if sockPath == "" {
			sockPath = defaultIPCSocketPath()
		}
		runIPCServer(modPath, sockPath)
		return
	}
	if strings.TrimSpace(*httpGetURL) != "" {
		out := strings.TrimSpace(*httpGetOut)
		if out == "" {
			log.Fatal("mir-tunnel: -http-output is required with -http-get")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 95*time.Second)
		defer cancel()
		if err := runHTTPGetToFile(ctx, modPath, strings.TrimSpace(*httpGetURL), out); err != nil {
			log.Fatalf("mir-tunnel http-get: %v", err)
		}
		os.Exit(0)
	}

	cfg := loadUserConfig(modPath)
	cfg.defaults()
	cfg.applyOutputModeSideEffects(modPath)
	applyProbeEngineForRefresh(&cfg, "", modPath)
	if !cfg.outputModeSub() && !cfg.outputModeConfFile() {
		log.Fatal("mir-tunnel: enabled_modes: укажите sub и/или conf_file")
	}
	if *debugFlag {
		cfg.Debug = true
	}
	if strings.TrimSpace(*logFileFlag) != "" {
		cfg.LogFile = strings.TrimSpace(*logFileFlag)
	}

	closer, err := initLogging(modPath, &cfg, *debugFlag, *logFileFlag)
	if err != nil {
		log.Fatal(err)
	}
	defer closer()

	singPath := strings.TrimSpace(*singboxFlag)
	if singPath == "" {
		singPath = filepath.Join(modPath, "config.json")
	}

	xrayPath := strings.TrimSpace(*xrayFlag)
	if xrayPath == "" {
		xrayPath = defaultXrayPath()
	}

	probeSingboxBin := strings.TrimSpace(*probeSingboxBinFlag)
	if probeSingboxBin == "" {
		probeSingboxBin = defaultSingboxBinForProbe(modPath)
	}

	proxyURL, err := resolveFetchProxySimple(*proxyFlag, singPath)
	if err != nil {
		log.Fatal(err)
	}

	st := &appState{}
	if cfg.outputModeSub() {
		st.set([]string{subCommentParsing}, "", 0, 0, 0)
	}

	ctx := context.Background()
	if *once {
		refresh(ctx, modPath, &cfg, proxyURL, xrayPath, probeSingboxBin, st, "", "")
		sh := st.snapshot()
		if sh.LastErr != "" {
			log.Print(sh.LastErr)
		}
		log.Printf("mir-tunnel once done: probe_engine=%s passed=%d/%d raw_vless=%d err=%q",
			cfg.ProbeEngine, sh.LastPassedProbe, sh.LastCandidates, sh.LastRawVless, sh.LastErr)
		closer()
		if cfg.outputModeConfFile() && !cfg.outputModeSub() {
			if sh.LastPassedProbe > 0 {
				os.Exit(0)
			}
			os.Exit(1)
		}
		if !linesHaveVless(sh.Lines) {
			os.Exit(1)
		}
		os.Exit(0)
	}

	if !cfg.outputModeSub() {
		log.Fatalf("mir-tunnel: enabled_modes=conf_file без sub — нужен флаг -once (shell cycle_refresh), не демон HTTP")
	}

	mux := http.NewServeMux()
	serveSub := func(w http.ResponseWriter, r *http.Request) {
		sh := st.snapshot()
		body := strings.Join(sh.Lines, "\n")
		if len(sh.Lines) == 0 {
			body = subCommentZero + "\n"
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if cfg.Base64Encode {
			fmt.Fprint(w, base64.StdEncoding.EncodeToString([]byte(body)))
			return
		}
		fmt.Fprint(w, body)
	}
	mux.HandleFunc("/sub", serveSub)
	mux.HandleFunc("/sub/", serveSub)
	mux.HandleFunc("/health/log", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if logDownloadToken != "" && r.URL.Query().Get("token") != logDownloadToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if resolvedLogPath == "" {
			http.Error(w, "log file not configured (set log_file or run with -debug)", http.StatusNotFound)
			return
		}
		f, err := os.Open(resolvedLogPath)
		if err != nil {
			http.Error(w, "log file not readable", http.StatusNotFound)
			return
		}
		defer f.Close()
		if _, err := f.Stat(); err != nil {
			http.Error(w, "log stat failed", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="proxy_parser_raw.log"`)
		_, _ = io.Copy(w, f)
	})
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			http.NotFound(w, r)
			return
		}
		sh := st.snapshot()
		vlessN := countVlessLines(sh.Lines)
		payload := map[string]any{
			"enabled_modes":   enabledModesLabel(&cfg),
			"ok":              linesHaveVless(sh.Lines),
			"count":           vlessN,
			"top_out":         cfg.TopOut,
			"last_error":      sh.LastErr,
			"last_updated":    sh.Updated.Unix(),
			"vless_from_subs": sh.LastRawVless,
			"candidates":      sh.LastCandidates,
			"passed_probe":    sh.LastPassedProbe,
			"hint":            "count = vless:// в текущей /sub (после top_out); passed_probe = прошли проверку до отбора",
			"debug":            appDebug,
			"log_file":         resolvedLogPath,
			"log_download":     "/health/log",
			"log_download_ok":  resolvedLogPath != "",
		}
		if logDownloadToken != "" {
			payload["log_download_auth"] = "required query token=..."
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(payload)
	})
	mux.HandleFunc("/probe/socks", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		probeURL := strings.TrimSpace(r.URL.Query().Get("url"))
		if probeURL == "" {
			if b, err := os.ReadFile(filepath.Join(modPath, ".socks_probe_url")); err == nil {
				probeURL = strings.TrimSpace(string(b))
			}
		}
		if probeURL == "" {
			probeURL = "http://connectivitycheck.gstatic.com/generate_204"
		}
		bindIface := readBindIfaceForFetch(modPath)
		timeout := 45 * time.Second
		if v := r.URL.Query().Get("timeout_sec"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n >= 3 && n <= 120 {
				timeout = time.Duration(n) * time.Second
			}
		}
		pctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		err := probeSocksChain(pctx, proxyURL, bindIface, probeURL)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"ok": "false", "error": err.Error(), "probe_url": probeURL})
			return
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"ok": "true", "probe_url": probeURL})
	})
	mux.HandleFunc("/refresh", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost && r.Method != http.MethodGet {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		mode := r.URL.Query().Get("mode")
		probeQ := strings.TrimSpace(r.URL.Query().Get("probe_engine"))
		runRefresh := func(ctx context.Context) {
			refresh(ctx, modPath, &cfg, proxyURL, xrayPath, probeSingboxBin, st, mode, probeQ)
		}
		// sync=1: дождаться конца этого refresh (предыдущий отменяется).
		if r.URL.Query().Get("sync") == "1" || r.URL.Query().Get("wait") == "1" {
			rr := refreshCoord.run(r.Context(), runRefresh)
			rr.wait()
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			if rr.wasCancelled() {
				w.WriteHeader(http.StatusConflict)
				fmt.Fprint(w, "refresh cancelled (superseded)\n")
				return
			}
			sh := st.snapshot()
			w.WriteHeader(http.StatusOK)
			fmt.Fprintf(w, "refresh done lines=%d err=%q\n", len(sh.Lines), sh.LastErr)
			return
		}
		refreshCoord.run(context.Background(), runRefresh)
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprint(w, "refresh started\n")
	})

	mux.HandleFunc("/refresh/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		sh := st.snapshot()
		lp := st.progressSnapshot()
		running := refreshCoord.isRunning()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"running":         running,
			"phase":           lp.Phase,
			"total":           lp.ProbeTotal,
			"tested":          lp.ProbeTested,
			"completed":       lp.ProbeTested,
			"passed":          lp.ProbePassed,
			"fetch_tried":     lp.FetchTried,
			"fetch_total":     lp.FetchTotal,
			"fetch_ok":        lp.FetchOK,
			"last_candidates": sh.LastCandidates,
			"last_passed":     sh.LastPassedProbe,
		})
	})

	mux.HandleFunc("/config", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			curCfg := loadUserConfig(modPath)
			curCfg.defaults()
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"subscription_urls":    curCfg.SubscriptionURLs,
				"refresh_interval_sec": curCfg.RefreshIntervalSec,
				"top_out":              curCfg.TopOut,
				"russia_exit_max":      curCfg.RussiaExitMax,
				"debug":                curCfg.Debug,
				"listen":               *listen,
			})
			return
		}
		if r.Method == http.MethodPut || r.Method == http.MethodPost {
			var req fileConfig
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "invalid json: "+err.Error(), http.StatusBadRequest)
				return
			}
			curCfg := loadUserConfig(modPath)
			if req.SubscriptionURLs != nil {
				curCfg.SubscriptionURLs = req.SubscriptionURLs
			}
			if req.RefreshIntervalSec > 0 {
				curCfg.RefreshIntervalSec = req.RefreshIntervalSec
			}
			if req.TopOut > 0 {
				curCfg.TopOut = req.TopOut
			}
			if req.RussiaExitMax != 0 {
				curCfg.RussiaExitMax = req.RussiaExitMax
			}
			curCfg.Debug = req.Debug

			if err := saveUserConfig(modPath, &curCfg); err != nil {
				http.Error(w, "save failed: "+err.Error(), http.StatusInternalServerError)
				return
			}
			cfg = curCfg
			cfg.defaults()
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "restart_required": false})
			return
		}
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	})

	mux.HandleFunc("/shutdown", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		go func() {
			time.Sleep(200 * time.Millisecond)
			os.Exit(0)
		}()
	})


	addr := strings.TrimSpace(*listen)
	if addr == "" {
		addr = "0.0.0.0:8080"
	}
	log.Printf("listen %s probe_engine=%s xray=%s singbox_probe=%q proxy=%q (GET /probe/socks — проверка цепочки SOCKS до /refresh)", addr, cfg.ProbeEngine, xrayPath, probeSingboxBin, proxyURL)
	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 12 * time.Second,
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("listen %s: %v", addr, err)
	}
	errCh := make(chan error, 1)
	go func() {
		err := srv.Serve(ln)
		errCh <- err
	}()
	// Box config.json: инкрементально при каждом passed (без restart по умолчанию) и финально в refresh (restart).
	// Сначала ядро принимает TCP на порту, потом — долгий стартовый refresh (иначе браузер «не открывает» /health).
	go func() {
		shellManaged := strings.TrimSpace(os.Getenv("MIR_TUNNEL_SKIP_STARTUP_REFRESH")) == "1"
		if shellManaged {
			// service.sh / cycle_refresh ведут расписание — иначе дубль с ticker (постоянная работа вместо раз в час).
			log.Printf("startup: shell-managed refresh (MIR_TUNNEL_SKIP_STARTUP_REFRESH=1); только POST /refresh, без внутреннего ticker")
			return
		}
		if cfg.RefreshIntervalSec <= 0 {
			log.Printf("startup: skip auto refresh (RefreshIntervalSec=0); use shell cycle_refresh or POST /refresh")
			return
		}
		t := time.NewTicker(time.Duration(cfg.RefreshIntervalSec) * time.Second)
		defer t.Stop()
		runTickerRefresh := func(runCtx context.Context) {
			refresh(runCtx, modPath, &cfg, proxyURL, xrayPath, probeSingboxBin, st, "", "")
		}
		refreshCoord.run(ctx, runTickerRefresh).wait()
		for range t.C {
			refreshCoord.run(ctx, runTickerRefresh)
		}
	}()
	if err := <-errCh; err != nil && err != http.ErrServerClosed {
		log.Fatalf("http: %v", err)
	}
}
