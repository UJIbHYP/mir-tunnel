package main

import (
	"context"
	"strings"
	"testing"
)

func TestRemarkFromScoredIpinfo429(t *testing.T) {
	ctx := context.Background()
	s := scoredLine{
		line:        "vless://uuid@example.com:443?security=tls#orig",
		exitIP:      "84.201.152.16",
		countryCode: countryCodeIpinfoRateLimit,
	}
	per := make(map[string]int)
	got := remarkFromScoredForSubscription(ctx, s, per, "wlan0", false)
	wantPrefix := "unknwn_1_84_201_152_16"
	if got != wantPrefix {
		t.Fatalf("remark=%q want %q", got, wantPrefix)
	}
	if !strings.Contains(got, "84_201_152_16") {
		t.Fatalf("remark should contain exit IP, got %q", got)
	}
}

func TestExitIPForRemark(t *testing.T) {
	if got := exitIPForRemark("2001:db8::1"); got != "2001_db8__1" {
		t.Fatalf("ipv6: got %q", got)
	}
	if got := exitIPForRemark("1.2.3.4"); got != "1_2_3_4" {
		t.Fatalf("ipv4: got %q", got)
	}
}
