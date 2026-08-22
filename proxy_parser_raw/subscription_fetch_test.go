package main

import (
	"runtime"
	"strings"
	"testing"
)

func TestSubscriptionFetchLabel(t *testing.T) {
	if got := subscriptionFetchLabel(nil); !strings.Contains(got, "turbopages") {
		t.Fatalf("no tun: %q", got)
	}
	if got := subscriptionFetchLabel([]string{"proxy0"}); !strings.Contains(got, "proxy0") || !strings.Contains(got, "plain HTTP") {
		t.Fatalf("with tun: %q", got)
	}
}

func TestURLHostIsLoopback(t *testing.T) {
	cases := []struct {
		u    string
		want bool
	}{
		{"http://127.0.0.1:8080/sub", true},
		{"https://localhost/foo", true},
		{"http://[::1]:9/x", true},
		{"https://example.com/sub", false},
		{"", false},
	}
	for _, c := range cases {
		if got := urlHostIsLoopback(c.u); got != c.want {
			t.Fatalf("%q: got %v want %v", c.u, got, c.want)
		}
	}
}

func TestSubscriptionFetchParallelism(t *testing.T) {
	cases := []struct {
		in, want int
	}{
		{0, 8},
		{4, 8},
		{8, 8},
		{12, 12},
		{16, 16},
		{32, 16},
		{100, 16},
	}
	for _, c := range cases {
		if got := subscriptionFetchParallelism(c.in); got != c.want {
			t.Fatalf("maxWorkers=%d: got %d want %d", c.in, got, c.want)
		}
	}
}

func TestNetIfaceIsUpOperstateUnknown(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux only")
	}
	// proxy0 на устройстве с Box часто operstate=unknown при рабочем VPN
	if !netIfaceIsUp("lo") {
		t.Fatal("lo should be up")
	}
}
