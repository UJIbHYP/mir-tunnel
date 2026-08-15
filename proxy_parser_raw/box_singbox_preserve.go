package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// boxSelectorPreserve — активный узел в Box config до перезаписи (tag и/или страна из cc_n_host).
type boxSelectorPreserve struct {
	Tag     string
	Country string // ISO 3166-1 alpha-2 upper
}

func countryFromBoxTag(tag string) string {
	tag = strings.TrimSpace(tag)
	if tag == "" || strings.EqualFold(tag, "direct") {
		return ""
	}
	parts := strings.SplitN(tag, "_", 2)
	if len(parts) == 0 {
		return ""
	}
	cc := strings.ToUpper(parts[0])
	if len(cc) != 2 {
		return ""
	}
	for _, c := range cc {
		if c < 'A' || c > 'Z' {
			return ""
		}
	}
	return cc
}

func readBoxSelectorPreserve(outPath, selectorTag string) boxSelectorPreserve {
	var p boxSelectorPreserve
	raw, err := os.ReadFile(outPath)
	if err != nil {
		return p
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return p
	}
	p = parseSelectorPreserveFromRoot(root, selectorTag)
	if now := queryClashSelectorNow(root, selectorTag); now != "" {
		p.Tag = now
		if p.Country == "" {
			p.Country = countryFromBoxTag(now)
		}
	}
	return p
}

func parseSelectorPreserveFromRoot(root map[string]any, selectorTag string) boxSelectorPreserve {
	var p boxSelectorPreserve
	obs, _ := root["outbounds"].([]any)
	for _, o := range obs {
		m, ok := o.(map[string]any)
		if !ok {
			continue
		}
		if !strings.EqualFold(fmt.Sprint(m["type"]), "selector") {
			continue
		}
		tag, _ := m["tag"].(string)
		if selectorTag != "" && !strings.EqualFold(strings.TrimSpace(tag), selectorTag) {
			continue
		}
		if def, ok := m["default"].(string); ok {
			p.Tag = strings.TrimSpace(def)
			p.Country = countryFromBoxTag(p.Tag)
		}
		break
	}
	return p
}

func parseClashControllerAddr(controller string) (host, port string) {
	controller = strings.TrimSpace(controller)
	if controller == "" {
		return "127.0.0.1", "9090"
	}
	if !strings.Contains(controller, ":") {
		controller = net.JoinHostPort(controller, "9090")
	}
	host, port, err := net.SplitHostPort(controller)
	if err != nil {
		return "127.0.0.1", "9090"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return host, port
}

func queryClashSelectorNow(root map[string]any, selectorTag string) string {
	exp, _ := root["experimental"].(map[string]any)
	if exp == nil {
		return ""
	}
	api, _ := exp["clash_api"].(map[string]any)
	if api == nil {
		return ""
	}
	ctl, _ := api["external_controller"].(string)
	secret, _ := api["secret"].(string)
	if strings.TrimSpace(selectorTag) == "" {
		selectorTag = selectorTagFromBoxTemplate(root)
	}
	host, port := parseClashControllerAddr(ctl)
	u := fmt.Sprintf("http://%s/proxies/%s", net.JoinHostPort(host, port), url.PathEscape(selectorTag))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return ""
	}
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		debugf("clash api %s: %v", u, err)
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, resp.Body)
		return ""
	}
	var body struct {
		Now string `json:"now"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body); err != nil {
		return ""
	}
	return strings.TrimSpace(body.Now)
}

func pickPreservedSelectorDefault(tags []string, prev boxSelectorPreserve) string {
	if len(tags) == 0 {
		return ""
	}
	has := func(tag string) bool {
		for _, t := range tags {
			if t == tag {
				return true
			}
		}
		return false
	}
	if prev.Tag != "" && has(prev.Tag) {
		return prev.Tag
	}
	cc := strings.ToUpper(strings.TrimSpace(prev.Country))
	if cc != "" {
		prefix := strings.ToLower(cc) + "_"
		for _, t := range tags {
			if strings.HasPrefix(strings.ToLower(t), prefix) {
				return t
			}
		}
	}
	return ""
}
