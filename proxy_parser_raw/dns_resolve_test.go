package main

import (
	"context"
	"sync"
	"testing"
)

func TestHostAsIPAndNeedsLookup(t *testing.T) {
	if hostAsIP("158.160.22.127") != "158.160.22.127" {
		t.Fatal("literal IP")
	}
	if hostNeedsLookup("158.160.22.127") {
		t.Fatal("IP should not need lookup")
	}
	if !hostNeedsLookup("example.com") {
		t.Fatal("hostname should need lookup")
	}
}

func TestUniqueHostsNeedingLookup(t *testing.T) {
	in := []string{"a.com", "a.com", "1.2.3.4", "b.com", ""}
	got := uniqueHostsNeedingLookup(in)
	if len(got) != 2 || got[0] != "a.com" || got[1] != "b.com" {
		t.Fatalf("unique: %v", got)
	}
}

func TestHostResolverCache(t *testing.T) {
	r := &hostResolver{cache: make(map[string]string)}
	r.mu.Lock()
	r.cache["cached.example"] = "9.9.9.9"
	r.mu.Unlock()
	if r.get("cached.example") != "9.9.9.9" {
		t.Fatal("cache get")
	}
	if r.lookupOne("127.0.0.1") != "127.0.0.1" {
		t.Fatal("literal via lookupOne")
	}
}

func TestResolveManyParallelRespectsCancel(t *testing.T) {
	r := &hostResolver{cache: make(map[string]string)}
	ctx, cancel := context.WithCancel(context.Background())
	hosts := make([]string, 200)
	for i := range hosts {
		hosts[i] = "slow-cancel-test.invalid"
	}
	var started sync.WaitGroup
	started.Add(1)
	go func() {
		started.Wait()
		cancel()
	}()
	started.Done()
	r.resolveManyParallel(ctx, hosts, 8, nil)
}

func TestDNSWorkerCount(t *testing.T) {
	if dnsWorkerCount(5, 64) != 5 {
		t.Fatal("cap to unique")
	}
	if dnsWorkerCount(100, 0) != 8 {
		t.Fatal("default 8")
	}
	if dnsWorkerCount(100, 4) != 4 {
		t.Fatal("respect max_workers")
	}
}
