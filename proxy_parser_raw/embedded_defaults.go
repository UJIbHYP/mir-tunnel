package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
)

// Встроенные URL подписок (fallback если shared/subscriptions.json недоступен).

var defaultSubscriptionURLs = []string{
	// REPLACE_WITH_YOUR_SUBSCRIPTION_URLS: добавьте свои URL подписок сюда.
	// Пример: "https://example.com/subscribe.txt",
}

type sharedSubscriptions struct {
	URLs          []string          `json:"urls"`
	TargetSubnets []string          `json:"target_subnets"`
	TestURLs      []string          `json:"test_urls"`
	ProviderMap   map[string]string `json:"provider_mapping"`
	LocationMap   map[string]string `json:"location_mapping"`
}

// loadSharedSubscriptions пытается загрузить shared/subscriptions.json.
// Ищет файл относительно moduleDir или от текущей директории.
// Возвращает nil если файл не найден.
func loadSharedSubscriptions(moduleDir string) *sharedSubscriptions {
	// Ищем shared/subscriptions.json рядом с moduleDir или выше
	candidates := []string{
		filepath.Join(moduleDir, "shared", "subscriptions.json"),
		filepath.Join(moduleDir, "..", "shared", "subscriptions.json"),
		filepath.Join(moduleDir, "..", "..", "parser_proxy", "shared", "subscriptions.json"),
	}
	for _, path := range candidates {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var subs sharedSubscriptions
		if err := json.Unmarshal(data, &subs); err != nil {
			log.Printf("mir-tunnel: shared/subscriptions.json: невалидный JSON: %v", err)
			continue
		}
		if len(subs.URLs) > 0 {
			log.Printf("mir-tunnel: загружено shared/subscriptions.json (%d URL) из %s", len(subs.URLs), path)
			return &subs
		}
	}
	return nil
}

// resolveSubscriptionURLs возвращает список URL подписок.
// Приоритет: parser_subscriptions.json > shared/subscriptions.json > embedded defaults.
func resolveSubscriptionURLs(moduleDir string, userCfgURLs []string) []string {
	// Если пользователь задал URL в parser_subscriptions.json — используем их
	if len(userCfgURLs) > 0 {
		return userCfgURLs
	}
	// Пытаемся загрузить из shared/subscriptions.json
	if shared := loadSharedSubscriptions(moduleDir); shared != nil {
		return shared.URLs
	}
	// Fallback на встроенные дефолты
	return defaultSubscriptionURLs
}

// resolveSharedTargetSubnets возвращает target_subnets из shared/subscriptions.json.
func resolveSharedTargetSubnets(moduleDir string) []string {
	if shared := loadSharedSubscriptions(moduleDir); shared != nil && len(shared.TargetSubnets) > 0 {
		return shared.TargetSubnets
	}
	return nil
}

// resolveSharedTestURLs возвращает test_urls из shared/subscriptions.json.
func resolveSharedTestURLs(moduleDir string) []string {
	if shared := loadSharedSubscriptions(moduleDir); shared != nil && len(shared.TestURLs) > 0 {
		return shared.TestURLs
	}
	return nil
}
