package main

import (
	"net"
	"net/url"
	"strings"
)

// Vless holds parsed proxy URI fields (vless / hysteria2 / trojan) for probe, /sub and Box.
type Vless struct {
	Scheme string // vless | hysteria2 | trojan
	UUID   string // vless uuid; trojan/hysteria2 password (hy2: user:pass при userpass)
	Host   string
	Port   string
	Params string
	Name   string
	Line   string
	IP     string // set after resolve for subnet filter
	// FromLocal: строка взята с локальной подписки (MIR_TUNNEL_LOCAL_SUBSCRIPTION_URL), не с внешних листов.
	FromLocal bool
	// dedupeKeyCache: вычисляется один раз при парсинге, переиспользуется в dedupeKey().
	dedupeKeyCache string
}

func parseVless(line string) *Vless {
	v := parseProxyURI(line)
	if v == nil || v.Scheme != schemeVless {
		return nil
	}
	return v
}

func parseQuery(raw string) map[string]string {
	out := make(map[string]string)
	raw = strings.ReplaceAll(raw, "&amp;", "&")
	for _, p := range strings.Split(raw, "&") {
		if p == "" {
			continue
		}
		k, v, ok := strings.Cut(p, "=")
		if !ok {
			out[k] = ""
			continue
		}
		if uv, err := url.QueryUnescape(v); err == nil {
			out[k] = uv
		} else {
			out[k] = v
		}
	}
	return out
}

func ipInSubnets(ipStr string, cidrs []string) bool {
	if len(cidrs) == 0 {
		return true
	}
	v, ok := parseIPToUint32(ipStr)
	if !ok {
		return false
	}
	for _, c := range cidrs {
		_, n, err := net.ParseCIDR(strings.TrimSpace(c))
		if err != nil {
			continue
		}
		start, end := cidrToRange(n)
		if v >= start && v <= end {
			return true
		}
	}
	return false
}
