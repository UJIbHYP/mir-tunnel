package main

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestCIDRWhitelistContains(t *testing.T) {
	tests := []struct {
		name   string
		cidrs  []string
		ip     string
		expect bool
	}{
		{
			name:   "single /24 match",
			cidrs:  []string{"10.0.0.0/24"},
			ip:     "10.0.0.1",
			expect: true,
		},
		{
			name:   "single /24 no match",
			cidrs:  []string{"10.0.0.0/24"},
			ip:     "10.0.1.1",
			expect: false,
		},
		{
			name:   "multiple CIDRs first match",
			cidrs:  []string{"10.0.0.0/24", "192.168.0.0/16"},
			ip:     "10.0.0.5",
			expect: true,
		},
		{
			name:   "multiple CIDRs second match",
			cidrs:  []string{"10.0.0.0/24", "192.168.0.0/16"},
			ip:     "192.168.1.1",
			expect: true,
		},
		{
			name:   "multiple CIDRs no match",
			cidrs:  []string{"10.0.0.0/24", "192.168.0.0/16"},
			ip:     "172.16.0.1",
			expect: false,
		},
		{
			name:   "large range /8",
			cidrs:  []string{"10.0.0.0/8"},
			ip:     "10.255.255.255",
			expect: true,
		},
		{
			name:   "exact boundary start",
			cidrs:  []string{"10.0.0.0/24"},
			ip:     "10.0.0.0",
			expect: true,
		},
		{
			name:   "exact boundary end",
			cidrs:  []string{"10.0.0.0/24"},
			ip:     "10.0.0.255",
			expect: true,
		},
		{
			name:   "just outside boundary",
			cidrs:  []string{"10.0.0.0/24"},
			ip:     "10.0.1.0",
			expect: false,
		},
		{
			name:   "empty whitelist",
			cidrs:  []string{},
			ip:     "10.0.0.1",
			expect: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wl := &cidrWhitelist{}
			for _, c := range tt.cidrs {
				_, ipNet, err := net.ParseCIDR(c)
				if err != nil {
					t.Fatalf("parse CIDR %s: %v", c, err)
				}
				start, end := cidrToRange(ipNet)
				wl.ranges = append(wl.ranges, cidrRange{start: start, end: end})
			}
			ip := net.ParseIP(tt.ip)
			if ip == nil {
				t.Fatalf("parse IP %s", tt.ip)
			}
			got := wl.contains(ip)
			if got != tt.expect {
				t.Errorf("contains(%s) = %v, want %v", tt.ip, got, tt.expect)
			}
		})
	}
}

func TestLoadCIDRWhitelist(t *testing.T) {
	content := `# comment
10.0.0.0/24
192.168.0.0/16

172.16.0.0/12
`
	dir := t.TempDir()
	path := filepath.Join(dir, "whitelist.txt")
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	wl, err := loadCIDRWhitelist(path)
	if err != nil {
		t.Fatalf("loadCIDRWhitelist: %v", err)
	}
	if wl.len() != 3 {
		t.Errorf("len() = %d, want 3", wl.len())
	}

	if !wl.contains(net.ParseIP("10.0.0.1")) {
		t.Error("expected 10.0.0.1 to be in whitelist")
	}
	if !wl.contains(net.ParseIP("192.168.1.1")) {
		t.Error("expected 192.168.1.1 to be in whitelist")
	}
	if !wl.contains(net.ParseIP("172.16.0.1")) {
		t.Error("expected 172.16.0.1 to be in whitelist")
	}
	if wl.contains(net.ParseIP("8.8.8.8")) {
		t.Error("expected 8.8.8.8 to NOT be in whitelist")
	}
}

func TestContainsIPString(t *testing.T) {
	wl := &cidrWhitelist{}
	for _, c := range []string{"10.0.0.0/24", "192.168.0.0/16"} {
		_, ipNet, _ := net.ParseCIDR(c)
		start, end := cidrToRange(ipNet)
		wl.ranges = append(wl.ranges, cidrRange{start: start, end: end})
	}

	tests := []struct {
		ip     string
		expect bool
	}{
		{"10.0.0.1", true},
		{"10.0.1.1", false},
		{"192.168.1.1", true},
		{"8.8.8.8", false},
		{"", false},
		{"abc", false},
		{"256.0.0.1", false},
	}
	for _, tt := range tests {
		got := wl.containsIPString(tt.ip)
		if got != tt.expect {
			t.Errorf("containsIPString(%q) = %v, want %v", tt.ip, got, tt.expect)
		}
	}
}

func TestParseIPToUint32(t *testing.T) {
	tests := []struct {
		ip     string
		expect uint32
		ok     bool
	}{
		{"0.0.0.0", 0, true},
		{"255.255.255.255", 0xFFFFFFFF, true},
		{"10.0.0.1", 0x0A000001, true},
		{"192.168.1.1", 0xC0A80101, true},
		{"", 0, false},
		{"abc", 0, false},
		{"256.0.0.1", 0, false},
		{"1.2.3", 0, false},
	}
	for _, tt := range tests {
		got, ok := parseIPToUint32(tt.ip)
		if ok != tt.ok || (ok && got != tt.expect) {
			t.Errorf("parseIPToUint32(%q) = (%v, %v), want (%v, %v)", tt.ip, got, ok, tt.expect, tt.ok)
		}
	}
}

func TestLoadCIDRWhitelistFileNotFound(t *testing.T) {
	_, err := loadCIDRWhitelist("/nonexistent/file.txt")
	if err == nil {
		t.Error("expected error for nonexistent file")
	}
}

func TestCIDRWhitelistNil(t *testing.T) {
	var wl *cidrWhitelist
	if wl.contains(net.ParseIP("10.0.0.1")) {
		t.Error("nil whitelist should not contain any IP")
	}
	if wl.len() != 0 {
		t.Errorf("nil whitelist len() = %d, want 0", wl.len())
	}
}

func TestMergeRanges(t *testing.T) {
	tests := []struct {
		name   string
		input  []cidrRange
		expect int
	}{
		{
			name:   "adjacent merge",
			input:  []cidrRange{{0, 255}, {256, 511}},
			expect: 1,
		},
		{
			name:   "overlapping merge",
			input:  []cidrRange{{0, 300}, {200, 500}},
			expect: 1,
		},
		{
			name:   "no merge",
			input:  []cidrRange{{0, 255}, {1000, 2000}},
			expect: 2,
		},
		{
			name:   "complex merge",
			input:  []cidrRange{{0, 100}, {50, 200}, {300, 400}, {350, 500}},
			expect: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mergeRanges(tt.input)
			if len(got) != tt.expect {
				t.Errorf("mergeRanges len = %d, want %d", len(got), tt.expect)
			}
		})
	}
}

func TestLoadCIDRWhitelistBinCache(t *testing.T) {
	content := `10.0.0.0/24
192.168.0.0/16
`
	dir := t.TempDir()
	path := filepath.Join(dir, "whitelist.txt")
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	wl1, err := loadCIDRWhitelist(path)
	if err != nil {
		t.Fatalf("first load: %v", err)
	}
	if wl1.len() != 2 {
		t.Errorf("first load len = %d, want 2", wl1.len())
	}

	binPath := path + ".bin"
	if _, err := os.Stat(binPath); os.IsNotExist(err) {
		t.Error("bin cache file not created")
	}

	wl2, err := loadCIDRWhitelist(path)
	if err != nil {
		t.Fatalf("second load (from bin): %v", err)
	}
	if wl2.len() != 2 {
		t.Errorf("second load len = %d, want 2", wl2.len())
	}
	if !wl2.contains(net.ParseIP("10.0.0.1")) {
		t.Error("bin cache: expected 10.0.0.1 to be in whitelist")
	}
}
