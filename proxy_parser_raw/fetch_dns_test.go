package main

import (
	"testing"
)

func TestRewriteLoopbackDNSServer(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"[::1]:53", "1.1.1.1:53"},
		{"127.0.0.1:53", "1.1.1.1:53"},
		{"localhost:53", "1.1.1.1:53"},
		{"8.8.8.8:53", "8.8.8.8:53"},
		{"1.1.1.1:853", "1.1.1.1:853"},
	}
	for _, tc := range tests {
		if got := rewriteLoopbackDNSServer(tc.in); got != tc.want {
			t.Errorf("rewriteLoopbackDNSServer(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDirectHTTPDialerAlwaysHasResolver(t *testing.T) {
	d := directHTTPDialer("")
	if d.Resolver == nil {
		t.Fatal("directHTTPDialer(\"\") must set Resolver for Android stub DNS")
	}
}
