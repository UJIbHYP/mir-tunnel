package main

import (
	"encoding/base64"
	"net/url"
	"strings"
)

// Поддерживаемые схемы подписок (по префиксу строки).
const (
	schemeVless      = "vless"
	schemeHysteria2  = "hysteria2"
	schemeTrojan     = "trojan"
)

func isProxyLine(ln string) bool {
	ln = strings.TrimSpace(ln)
	return strings.HasPrefix(ln, "vless://") ||
		strings.HasPrefix(ln, "hy2://") ||
		strings.HasPrefix(ln, "hysteria2://") ||
		strings.HasPrefix(ln, "trojan://")
}

// extractProxyLines: vless://, hy2://, hysteria2://, trojan:// из plain/base64 подписки.
func extractProxyLines(body []byte) []string {
	s := string(body)
	var lines []string
	if dec, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s)); err == nil && len(dec) > 16 {
		s = string(dec)
	}
	for _, ln := range strings.Split(s, "\n") {
		ln = strings.TrimSpace(ln)
		if isProxyLine(ln) {
			lines = append(lines, ln)
		}
	}
	return lines
}

func proxyLinesOnly(lines []string) []string {
	var out []string
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if isProxyLine(ln) {
			out = append(out, ln)
		}
	}
	return out
}

func countProxyLines(lines []string) int {
	n := 0
	for _, ln := range lines {
		if isProxyLine(ln) {
			n++
		}
	}
	return n
}

// parseProxyURI: vless://, hy2://, hysteria2://, trojan:// → Vless (UUID = uuid или password / user:pass).
func parseProxyURI(line string) *Vless {
	line = strings.TrimSpace(line)
	if line == "" {
		return nil
	}
	schemeKind := ""
	switch {
	case strings.HasPrefix(line, "vless://"):
		schemeKind = schemeVless
	case strings.HasPrefix(line, "hy2://"), strings.HasPrefix(line, "hysteria2://"):
		schemeKind = schemeHysteria2
	case strings.HasPrefix(line, "trojan://"):
		schemeKind = schemeTrojan
	default:
		return nil
	}
	u, err := url.Parse(line)
	if err != nil {
		return nil
	}
	host := u.Hostname()
	port := u.Port()
	if host == "" || port == "" {
		return nil
	}
	auth := proxyAuthFromURL(u, schemeKind)
	if auth == "" {
		return nil
	}
	name := ""
	if frag := u.Fragment; frag != "" {
		if dec, err := url.QueryUnescape(frag); err == nil {
			name = dec
		} else {
			name = frag
		}
	}
	v := &Vless{
		Scheme: schemeKind,
		UUID:   auth,
		Host:   host,
		Port:   port,
		Params: u.RawQuery,
		Name:   name,
		Line:   line,
	}
	v.dedupeKeyCache = computeDedupeKey(v)
	return v
}

func proxyAuthFromURL(u *url.URL, schemeKind string) string {
	if u.User == nil {
		return ""
	}
	user := u.User.Username()
	pass, _ := u.User.Password()
	switch schemeKind {
	case schemeVless:
		return user
	case schemeHysteria2:
		// sing-box: userpass официального Hy2 = "user:password" в поле password.
		if pass != "" {
			return user + ":" + pass
		}
		return user
	case schemeTrojan:
		if pass != "" {
			return pass
		}
		return user
	default:
		return ""
	}
}
