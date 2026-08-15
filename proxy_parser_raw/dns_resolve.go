package main

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const dnsResolveWorkersMax = 32

// hostResolver: кэш hostname→IP и параллельный resolve для фильтра target_subnets.
type hostResolver struct {
	mu    sync.RWMutex
	cache map[string]string
}

var globalDNS = &hostResolver{cache: make(map[string]string)}

func hostAsIP(host string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.String()
	}
	return ""
}

func hostNeedsLookup(host string) bool {
	return hostAsIP(host) == "" && strings.TrimSpace(host) != ""
}

func uniqueHostsNeedingLookup(hosts []string) []string {
	seen := make(map[string]struct{}, len(hosts))
	out := make([]string, 0, len(hosts))
	for _, h := range hosts {
		h = strings.TrimSpace(h)
		if !hostNeedsLookup(h) {
			continue
		}
		if _, ok := seen[h]; ok {
			continue
		}
		seen[h] = struct{}{}
		out = append(out, h)
	}
	return out
}

func hostsFromVless(vv []*Vless) []string {
	hosts := make([]string, 0, len(vv))
	for _, v := range vv {
		if v != nil {
			hosts = append(hosts, v.Host)
		}
	}
	return hosts
}

func dnsWorkerCount(uniqueHosts, maxWorkers int) int {
	w := maxWorkers
	if w < 1 {
		w = 8
	}
	if w > dnsResolveWorkersMax {
		w = dnsResolveWorkersMax
	}
	if uniqueHosts > 0 && w > uniqueHosts {
		w = uniqueHosts
	}
	if w < 1 {
		w = 1
	}
	return w
}

func (r *hostResolver) get(host string) string {
	if ip := hostAsIP(host); ip != "" {
		return ip
	}
	r.mu.RLock()
	ip, ok := r.cache[host]
	r.mu.RUnlock()
	if ok {
		return ip
	}
	return ""
}

func (r *hostResolver) lookupOne(host string) string {
	if ip := hostAsIP(host); ip != "" {
		return ip
	}
	r.mu.RLock()
	if ip, ok := r.cache[host]; ok {
		r.mu.RUnlock()
		return ip
	}
	r.mu.RUnlock()

	ips, err := net.LookupHost(host)
	ip := ""
	if err == nil && len(ips) > 0 {
		ip = ips[0]
	}
	r.mu.Lock()
	if prev, ok := r.cache[host]; ok {
		ip = prev
	} else {
		r.cache[host] = ip
	}
	r.mu.Unlock()
	return ip
}

// resolveManyParallel: DNS для уникальных hostname; onProgress — done/total (можно троттлить снаружи).
func (r *hostResolver) resolveManyParallel(ctx context.Context, hosts []string, workers int, onProgress func(done, total int)) {
	hosts = uniqueHostsNeedingLookup(hosts)
	total := len(hosts)
	if total == 0 {
		if onProgress != nil {
			onProgress(0, 0)
		}
		return
	}
	if workers < 1 {
		workers = 1
	}
	if workers > dnsResolveWorkersMax {
		workers = dnsResolveWorkersMax
	}
	if workers > total {
		workers = total
	}

	var done atomic.Int32
	if onProgress != nil {
		onProgress(0, total)
	}

	jobs := make(chan string, workers*2)
	var wg sync.WaitGroup
	worker := func() {
		defer wg.Done()
		for host := range jobs {
			if ctx.Err() != nil {
				return
			}
			r.lookupOne(host)
			if onProgress != nil {
				onProgress(int(done.Add(1)), total)
			}
		}
	}
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go worker()
	}
sendLoop:
	for _, h := range hosts {
		select {
		case <-ctx.Done():
			break sendLoop
		case jobs <- h:
		}
	}
	close(jobs)
	wg.Wait()
	if onProgress != nil && ctx.Err() == nil {
		onProgress(total, total)
	}
}

type subnetFilterProgress struct {
	lastNotify time.Time
	moduleDir  string
}

func newSubnetFilterProgress(moduleDir string) *subnetFilterProgress {
	return &subnetFilterProgress{moduleDir: strings.TrimSpace(moduleDir), lastNotify: time.Time{}}
}

func (p *subnetFilterProgress) notify(done, total int) {
	if p == nil || p.moduleDir == "" || total <= 0 {
		return
	}
	if done != total && done != 1 && time.Since(p.lastNotify) < 10*time.Second {
		return
	}
	runModuleNotifyUser(p.moduleDir, fmt.Sprintf("Фильтр по подсетям: %d/%d", done, total))
	p.lastNotify = time.Now()
}

// resolveHostsForSubnetFilter: параллельный DNS перед отбором candidates (target_subnets / cidr_whitelist).
func resolveHostsForSubnetFilter(ctx context.Context, moduleDir string, cfg *fileConfig, vv []*Vless) {
	if cfg == nil || len(vv) == 0 {
		return
	}
	if len(cfg.TargetSubnets) == 0 && strings.TrimSpace(cfg.CIDRWhitelistPath) == "" {
		return
	}
	hosts := uniqueHostsNeedingLookup(hostsFromVless(vv))
	if len(hosts) == 0 {
		return
	}
	workers := dnsWorkerCount(len(hosts), cfg.MaxWorkers)
	prog := newSubnetFilterProgress(moduleDir)
	debugf("dns parallel: unique_hostnames=%d workers=%d", len(hosts), workers)
	globalDNS.resolveManyParallel(ctx, hosts, workers, prog.notify)
}

func resolveHost(host string) string {
	return globalDNS.lookupOne(host)
}
