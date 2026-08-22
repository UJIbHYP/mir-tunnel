package main

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	subscriptionFetchTimeout      = 15 * time.Second
	subscriptionFetchParallelMin  = 8
	subscriptionFetchParallelMax  = 16
	subscriptionFetchNotifyPeriod = 10 * time.Second
)

type subscriptionLineItem struct {
	line      string
	fromLocal bool
}

func subscriptionFetchParallelism(maxWorkers int) int {
	n := maxWorkers
	if n < subscriptionFetchParallelMin {
		n = subscriptionFetchParallelMin
	}
	if n > subscriptionFetchParallelMax {
		n = subscriptionFetchParallelMax
	}
	return n
}

// urlHostIsLoopback: подписка с 127.0.0.1 — только через SOCKS (локальный парсер).
func urlHostIsLoopback(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Hostname() == "" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	if h == "localhost" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// vpnTunActive: UP proxy0 или tun0 — качаем подписки «как curl», без выбора iface.
func vpnTunActive() bool {
	return len(listSubscriptionTunIfaces()) > 0
}

// netIfaceIsUp: как mir_tunnel_net_iface_is_up в shell — operstate up|unknown, иначе FlagUp.
// На Android Box proxy0 часто operstate=unknown при UP в ip link; Go FlagUp тогда ложно «down».
func netIfaceIsUp(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	// Android: GOOS=android (не linux), но sysfs operstate тот же.
	if runtime.GOOS == "linux" || runtime.GOOS == "android" {
		if b, err := os.ReadFile(filepath.Join("/sys/class/net", name, "operstate")); err == nil {
			switch strings.TrimSpace(string(b)) {
			case "up", "unknown":
				return true
			case "down":
				return false
			}
		}
	}
	ifi, err := net.InterfaceByName(name)
	if err != nil {
		return false
	}
	return ifi.Flags&net.FlagUp != 0
}

// listSubscriptionTunIfaces: только проверка UP proxy0/tun0 (не для bind).
func listSubscriptionTunIfaces() []string {
	if runtime.GOOS != "linux" && runtime.GOOS != "android" {
		return nil
	}
	if strings.TrimSpace(os.Getenv("MIR_TUNNEL_SUBSCRIPTION_TUN_FETCH")) == "0" {
		return nil
	}
	prefer := []string{"proxy0", "tun0"}
	var out []string
	for _, name := range prefer {
		if netIfaceIsUp(name) {
			out = append(out, name)
		}
	}
	return out
}

func subscriptionFetchLabel(tunIfaces []string) string {
	if len(tunIfaces) == 0 {
		return "подписки: нет UP proxy0/tun0 — turbopages (основной) / SOCKS-VK (fallback)"
	}
	return "подписки: VPN UP (" + strings.Join(tunIfaces, "+") + ") — plain HTTP; при пустом — mobile bind / turbopages / SOCKS"
}

// buildPlainSubscriptionClient: GET через системную маршрутизацию (трафик Box/proxy0 по таблице маршрутов).
// Тот же directHTTPDialer, что и для clearnet: PreferGo + подмена [::1]:53 → 8.8.8.8 (без bind — не уводим на ccmni в обход TUN).
func buildPlainSubscriptionClient(timeout time.Duration) (*http.Client, error) {
	return newHTTPClient("", timeout, "")
}

// turbopagesOpts — параметры скачивания через Yandex turbopages.
type turbopagesOpts struct {
	enabled   bool
	lang      string
	bindIface string
}

// tryTurbopages: единая попытка скачивания через Yandex turbopages (основной способ без tun,
// финальный fallback при UP proxy0/tun0).
func tryTurbopages(ctx context.Context, rawURL string, tpOpts turbopagesOpts) ([]byte, string) {
	if !tpOpts.enabled {
		return nil, ""
	}
	b, err := fetchViaTurbopages(ctx, rawURL, tpOpts.bindIface, tpOpts.lang)
	if err == nil && len(b) > 0 {
		return b, "turbopages"
	}
	debugf("turbopages fetch empty/err url=%s err=%v", rawURL, err)
	return nil, ""
}

// fetchRemoteSubscriptionBody: при UP proxy0/tun0 — plain HTTP (затем mobile bind / SOCKS / turbopages);
// при отсутствии tun — Yandex turbopages как основной способ, затем SOCKS/VK или direct+bind как fallback.
func fetchRemoteSubscriptionBody(ctx context.Context, rawURL string, plainClient, legacy, bindFallback *http.Client, socksProxyURL string, tpOpts turbopagesOpts) (body []byte, via string) {
	if urlHostIsLoopback(rawURL) {
		if legacy == nil {
			return nil, ""
		}
		b := fetchBody(ctx, legacy, rawURL)
		if len(b) > 0 {
			return b, "loopback+SOCKS"
		}
		return nil, ""
	}
	if plainClient != nil {
		b := fetchBody(ctx, plainClient, rawURL)
		if len(b) > 0 {
			return b, "plain-http"
		}
		debugf("fetch plain-http empty, url=%s", rawURL)
		if bindFallback != nil {
			b = fetchBody(ctx, bindFallback, rawURL)
			if len(b) > 0 {
				return b, "mobile+bind"
			}
		}
		if strings.TrimSpace(socksProxyURL) != "" && legacy != nil {
			b := fetchBody(ctx, legacy, rawURL)
			if len(b) > 0 {
				return b, "SOCKS/VK"
			}
		}
		if b, v := tryTurbopages(ctx, rawURL, tpOpts); len(b) > 0 {
			return b, v
		}
		return nil, ""
	}
	// Нет plain-клиента (нет UP proxy0/tun0): основной способ — Yandex turbopages (обход блокировок),
	// затем legacy (SOCKS/VK или direct+bind) как fallback.
	if b, v := tryTurbopages(ctx, rawURL, tpOpts); len(b) > 0 {
		return b, v
	}
	if legacy != nil {
		b := fetchBody(ctx, legacy, rawURL)
		if len(b) > 0 {
			if strings.TrimSpace(socksProxyURL) != "" {
				return b, "SOCKS/VK"
			}
			return b, "direct+bind"
		}
	}
	return nil, ""
}

// fetchAllSubscriptionURLs: параллельная загрузка списков (8–16 потоков, таймаут subscriptionFetchTimeout).
func fetchAllSubscriptionURLs(
	ctx context.Context,
	urls []string,
	localNorm string,
	plainClient, legacyClient, bindFallbackClient *http.Client,
	socksProxyURL string,
	workers int,
	onProgress func(urlsTried, urlsTotal, fetchOK, lineCount int),
	useTextproxy bool, textproxyLang, bindIface string,
) (items []subscriptionLineItem, fetchOK, urlsTried int) {
	tpOpts := turbopagesOpts{enabled: useTextproxy, lang: textproxyLang, bindIface: bindIface}
	total := len(urls)
	if total == 0 {
		return nil, 0, 0
	}
	if workers < 1 {
		workers = 1
	}
	if workers > total {
		workers = total
	}

	type job struct {
		url string
	}
	jobs := make(chan job, workers*2)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var triedAtomic, okAtomic atomic.Int32
	lastNotify := time.Now()

	notify := func(force bool) {
		if onProgress == nil {
			return
		}
		t := int(triedAtomic.Load())
		o := int(okAtomic.Load())
		mu.Lock()
		lc := len(items)
		mu.Unlock()
		if force || t >= total || time.Since(lastNotify) >= subscriptionFetchNotifyPeriod {
			onProgress(t, total, o, lc)
			lastNotify = time.Now()
		}
	}

	workerFn := func() {
		defer wg.Done()
		for j := range jobs {
			if ctx.Err() != nil {
				return
			}
			body, via := fetchRemoteSubscriptionBody(ctx, j.url, plainClient, legacyClient, bindFallbackClient, socksProxyURL, tpOpts)
			triedAtomic.Add(1)
			if len(body) == 0 {
				notify(false)
				continue
			}
			okAtomic.Add(1)
			chunk := extractVlessLines(body)
			fromLoc := localNorm != "" && normSubscriptionURL(j.url) == localNorm
			debugf("fetch OK via=%s url=%s body_bytes=%d vless_lines_chunk=%d from_local=%v", via, j.url, len(body), len(chunk), fromLoc)
			mu.Lock()
			for _, ln := range chunk {
				items = append(items, subscriptionLineItem{line: ln, fromLocal: fromLoc})
			}
			mu.Unlock()
			notify(false)
		}
	}

	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go workerFn()
	}
sendLoop:
	for _, u := range urls {
		select {
		case <-ctx.Done():
			break sendLoop
		case jobs <- job{url: u}:
		}
	}
	close(jobs)
	wg.Wait()
	notify(true)
	return items, int(okAtomic.Load()), int(triedAtomic.Load())
}
