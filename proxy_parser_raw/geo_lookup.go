package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// countryCodeIpinfoRateLimit: ipinfo.io HTTP 429 — узел рабочий, страну не знаем; имя unknwn_n_<exit_ip>.
const countryCodeIpinfoRateLimit = "UNKNWN"

// geoHTTPClient: переиспользуемый HTTP-клиент для geo-запросов (ipinfo.io).
var (
	geoHTTPClientOnce sync.Once
	geoHTTPClient     *http.Client
)

func getGeoHTTPClient() *http.Client {
	geoHTTPClientOnce.Do(func() {
		geoHTTPClient = &http.Client{
			Timeout: 12 * time.Second,
			Transport: &http.Transport{
				MaxIdleConns:        4,
				MaxIdleConnsPerHost: 2,
				IdleConnTimeout:     60 * time.Second,
			},
		}
	})
	return geoHTTPClient
}

// geoCodeCache: кэш IP → countryCode между refresh-циклами.
type geoCodeCache struct {
	mu    sync.RWMutex
	cache map[string]string
}

var globalGeoCache = &geoCodeCache{cache: make(map[string]string)}

func (c *geoCodeCache) get(ip string) (string, bool) {
	c.mu.RLock()
	v, ok := c.cache[ip]
	c.mu.RUnlock()
	return v, ok
}

func (c *geoCodeCache) set(ip, cc string) {
	c.mu.Lock()
	c.cache[ip] = cc
	c.mu.Unlock()
}

func (c *geoCodeCache) reset() {
	c.mu.Lock()
	c.cache = make(map[string]string)
	c.mu.Unlock()
}

func isIpinfoTestURL(u string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(u)), "ipinfo.io")
}

func ipinfoRateLimitFromErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), "HTTP 429")
}

// exitIPForRemark: хвост remark при UNKNWN — exit IP (не hostname vless).
func exitIPForRemark(ip string) string {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return ""
	}
	ip = strings.ReplaceAll(ip, ":", "_")
	return strings.ReplaceAll(ip, ".", "_")
}

// ipPathSegment: IPv6 в пути без PathEscape (иначе ломаются ::); IPv4 тоже ок.
func ipPathSegment(ip string) string {
	ip = strings.TrimSpace(ip)
	if strings.Contains(ip, ":") {
		return ip
	}
	return url.PathEscape(ip)
}

func lookupCountryCodeIpInfo(ctx context.Context, bindIface, ip string) (string, error) {
	seg := ipPathSegment(ip)
	u := "https://ipinfo.io/" + seg + "/json"
	client, err := newHTTPClient("", 12*time.Second, bindIface)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "proxy_parser_raw/1")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if err != nil {
		return "", err
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		if ip, _ := parseIpInfoJSON(b); ip != "" {
			debugf("geo ipinfo %s: HTTP 429, country=%s", ip, countryCodeIpinfoRateLimit)
		}
		return countryCodeIpinfoRateLimit, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("ipinfo.io HTTP %d", resp.StatusCode)
	}
	var jr struct {
		Country string `json:"country"`
	}
	if err := json.Unmarshal(b, &jr); err != nil {
		return "", err
	}
	cc := strings.ToUpper(strings.TrimSpace(jr.Country))
	if len(cc) != 2 {
		return "", fmt.Errorf("ipinfo.io: no 2-letter country in response")
	}
	return cc, nil
}

// lookupCountryCode — ISO по публичному IP через ipinfo.io (с bindIface и без).
// Использует кэш IP→countryCode между refresh-циклами.
func lookupCountryCode(ctx context.Context, bindIface, ip string) (string, error) {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return "", fmt.Errorf("empty ip")
	}
	if cc, ok := globalGeoCache.get(ip); ok {
		return cc, nil
	}
	var lastErr error
	for _, iface := range []string{bindIface, ""} {
		c, err := lookupCountryCodeIpInfo(ctx, iface, ip)
		if err == nil && c != "" {
			globalGeoCache.set(ip, c)
			return c, nil
		}
		lastErr = err
		if err != nil {
			debugf("geo code ipinfo bind=%q ip=%s: %v", iface, ip, err)
		}
	}
	if lastErr != nil {
		return "", lastErr
	}
	return "", fmt.Errorf("ipinfo: no country code for %s", ip)
}
