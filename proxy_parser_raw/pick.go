package main

import (
	"context"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Суффикс в конце #имени: _old → _old1 → _old2 … (только для локальной подписки).
var reOldTail = regexp.MustCompile(`(?i)_old(\d*)$`)

type scoredLine struct {
	line        string
	ms          float64
	mbps        float64 // скорость Cachefly (и т.п.), Мбит/с; 0 если не мерили или сбой
	exitIP      string  // выходной IP из ответа ipinfo.io через xray SOCKS
	country     string  // совпадает с countryCode (для RU-фильтра по имени)
	countryCode string  // ISO из ipinfo; в имени cc + номер + exit IP
	fromLocal   bool    // локальная подписка: суффикс _old → _old1 → _old2 … по предыдущему #remark
}

func containsScored(hay []scoredLine, needle scoredLine) bool {
	for _, h := range hay {
		if h.line == needle.line {
			return true
		}
	}
	return false
}

// exitLooksRussia: российский выход по коду RU (ipinfo) или по полю country.
func exitLooksRussia(s scoredLine) bool {
	if strings.TrimSpace(strings.ToUpper(s.countryCode)) == "RU" {
		return true
	}
	c := strings.ToLower(strings.TrimSpace(s.country))
	if c == "" {
		return false
	}
	return strings.Contains(c, "russia") || strings.Contains(c, "росси")
}

// pickTopWithExitRussiaRule: topN лучших; не больше maxRussia строк с российским exit IP, остальные — иностранные.
// Порядок как раньше: сначала иностранные (почти до topN), затем до maxRussia российских, добор иностранными.
func pickTopWithExitRussiaRule(sorted []scoredLine, topN, maxRussia int) []scoredLine {
	if topN <= 0 {
		topN = 35
	}
	if maxRussia < 0 {
		maxRussia = 0
	}
	var foreign, russian []scoredLine
	for _, s := range sorted {
		if exitLooksRussia(s) {
			russian = append(russian, s)
		} else {
			foreign = append(foreign, s)
		}
	}
	maxTakeRu := maxRussia
	if len(russian) < maxTakeRu {
		maxTakeRu = len(russian)
	}
	limitForeign := topN - maxTakeRu
	if limitForeign < 0 {
		limitForeign = 0
	}
	out := make([]scoredLine, 0, topN)
	for i := 0; i < len(foreign) && len(out) < limitForeign; i++ {
		out = append(out, foreign[i])
	}
	for i := 0; i < maxTakeRu && len(out) < topN; i++ {
		out = append(out, russian[i])
	}
	for i := 0; i < len(foreign) && len(out) < topN; i++ {
		if containsScored(out, foreign[i]) {
			continue
		}
		out = append(out, foreign[i])
	}
	return out
}

// vlessRemarkFromLine — расшифрованный #remark из vless://…#…
func vlessRemarkFromLine(line string) string {
	line = strings.TrimSpace(line)
	i := strings.LastIndexByte(line, '#')
	if i < 0 {
		return ""
	}
	frag := line[i+1:]
	u, err := url.QueryUnescape(frag)
	if err != nil || u == "" {
		return frag
	}
	return u
}

// nextLocalOldSuffix по **предыдущему** полному remark: нет хвоста _old → "_old"; было "_old" → "_old1"; было "_oldN" → "_old(N+1)".
func nextLocalOldSuffix(prevFullRemark string) string {
	prevFullRemark = strings.TrimSpace(prevFullRemark)
	if prevFullRemark == "" {
		return "_old"
	}
	m := reOldTail.FindStringSubmatch(prevFullRemark)
	if m == nil {
		return "_old"
	}
	if m[1] == "" {
		return "_old1"
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return "_old1"
	}
	return "_old" + strconv.Itoa(n+1)
}

// mergeLocalOldRemarkProgressive обновляет #имя целиком (режим без гео-переименования).
func mergeLocalOldRemarkProgressive(prevName string) string {
	prevName = strings.TrimSpace(prevName)
	if prevName == "" {
		return "local_old"
	}
	m := reOldTail.FindStringSubmatch(prevName)
	if m == nil {
		return prevName + "_old"
	}
	prefix := strings.TrimSuffix(prevName, m[0])
	prefix = strings.TrimRight(prefix, "_")
	prefix = strings.TrimSpace(prefix)
	return prefix + nextLocalOldSuffix(prevName)
}

func vlessWithRemark(line, remark string) string {
	line = strings.TrimSpace(line)
	i := strings.LastIndexByte(line, '#')
	base := line
	if i >= 0 {
		base = line[:i]
	}
	return base + "#" + url.QueryEscape(remark)
}

func appendLocalOldToVlessRemark(line string) string {
	line = strings.TrimSpace(line)
	if line == "" {
		return line
	}
	i := strings.LastIndexByte(line, '#')
	if i < 0 {
		return line + "#" + url.QueryEscape(mergeLocalOldRemarkProgressive(""))
	}
	frag := line[i+1:]
	name, err := url.QueryUnescape(frag)
	if err != nil || name == "" {
		name = frag
	}
	newName := mergeLocalOldRemarkProgressive(name)
	return line[:i] + "#" + url.QueryEscape(newName)
}

// hostForVlessRemark: host из URI (vless/hy2/trojan), не exit IP.
func hostForVlessRemark(line string) string {
	p := parseProxyURI(line)
	if p == nil {
		return "unknown"
	}
	h := strings.TrimSpace(p.Host)
	if h == "" {
		return "unknown"
	}
	if strings.Contains(h, ":") {
		return strings.ReplaceAll(h, ":", "_")
	}
	return h
}

// remarkFromScoredForSubscription — фрагмент #имени (cc_n_host + _old для локальной); perCodeNext — счётчики по коду.
func remarkFromScoredForSubscription(ctx context.Context, s scoredLine, perCodeNext map[string]int, bindIface string, geoLookup bool) string {
	code := strings.ToUpper(strings.TrimSpace(s.countryCode))
	if geoLookup && code == "" && strings.TrimSpace(s.exitIP) != "" {
		if c2, err := lookupCountryCode(ctx, bindIface, s.exitIP); err == nil && c2 != "" {
			code = c2
		} else if ipinfoRateLimitFromErr(err) {
			code = countryCodeIpinfoRateLimit
		} else if err != nil {
			debugf("geo code fallback exitIP=%s: %v", s.exitIP, err)
		}
	}
	if code == "" {
		code = "XX"
	}
	perCodeNext[code]++
	n := perCodeNext[code]
	cc := strings.ToLower(code)
	var tail string
	if strings.EqualFold(code, countryCodeIpinfoRateLimit) {
		tail = exitIPForRemark(s.exitIP)
		if tail == "" {
			tail = hostForVlessRemark(s.line)
		}
	} else {
		tail = hostForVlessRemark(s.line)
	}
	remark := cc + "_" + strconv.Itoa(n) + "_" + tail
	if s.fromLocal {
		remark += nextLocalOldSuffix(vlessRemarkFromLine(s.line))
	}
	return remark
}

// renamePickedByCountry: имена «cc_n_host», host — из vless://; страна по exit (ipinfo). Локально — суффикс _old…
func renamePickedByCountry(ctx context.Context, picked []scoredLine, bindIface string, geoLookup bool) []string {
	if len(picked) == 0 {
		return nil
	}
	out := make([]string, 0, len(picked))
	perCodeNext := make(map[string]int)
	for _, s := range picked {
		remark := remarkFromScoredForSubscription(ctx, s, perCodeNext, bindIface, geoLookup)
		out = append(out, vlessWithRemark(s.line, remark))
	}
	return out
}

// renameGeoTimeout — лимит контекста для rename (догрузка кода страны по exit IP).
func renameGeoTimeout(pickedLineCount int) time.Duration {
	if pickedLineCount < 0 {
		pickedLineCount = 0
	}
	d := time.Duration(20+pickedLineCount*12) * time.Second
	if d > 180*time.Second {
		d = 180 * time.Second
	}
	return d
}

func scoredLineDedupeKey(s scoredLine) string {
	p := parseProxyURI(s.line)
	if p == nil {
		return ""
	}
	return dedupeKey(p)
}

// pickSortAndRenameAll: сортировка, top-N (RU-квота), имена для всех passed — сначала в порядке picked (как в /sub),
// счётчики cc_n продолжаются для остальных успешных.
func pickSortAndRenameAll(ctx context.Context, passed []scoredLine, topN, maxRU int, bindIface string, skipRename, skipGeo bool) (picked []scoredLine, topNLines []string, byKey map[string]string) {
	if len(passed) == 0 {
		return nil, nil, nil
	}
	pc := make([]scoredLine, len(passed))
	copy(pc, passed)
	sortScoredForPick(pc)
	picked = pickTopWithExitRussiaRule(pc, topN, maxRU)
	if skipRename {
		byKey = make(map[string]string)
		for _, s := range pc {
			k := scoredLineDedupeKey(s)
			if k == "" {
				continue
			}
			ln := s.line
			if s.fromLocal {
				ln = appendLocalOldToVlessRemark(s.line)
			}
			byKey[k] = ln
		}
		topNLines = make([]string, 0, len(picked))
		for _, s := range picked {
			if ln, ok := byKey[scoredLineDedupeKey(s)]; ok {
				topNLines = append(topNLines, ln)
			}
		}
		return picked, topNLines, byKey
	}
	geoLookup := !skipGeo
	perCodeNext := make(map[string]int)
	byKey = make(map[string]string)
	inPick := make(map[string]struct{})
	for _, s := range picked {
		k := scoredLineDedupeKey(s)
		if k == "" {
			continue
		}
		inPick[k] = struct{}{}
		remark := remarkFromScoredForSubscription(ctx, s, perCodeNext, bindIface, geoLookup)
		byKey[k] = vlessWithRemark(s.line, remark)
	}
	for _, s := range pc {
		k := scoredLineDedupeKey(s)
		if k == "" {
			continue
		}
		if _, ok := inPick[k]; ok {
			continue
		}
		remark := remarkFromScoredForSubscription(ctx, s, perCodeNext, bindIface, geoLookup)
		byKey[k] = vlessWithRemark(s.line, remark)
	}
	topNLines = make([]string, 0, len(picked))
	for _, s := range picked {
		if ln, ok := byKey[scoredLineDedupeKey(s)]; ok {
			topNLines = append(topNLines, ln)
		}
	}
	return picked, topNLines, byKey
}

// RenderSubscriptionLinesFromCandidates — единая цепочка имён для /sub: sort → pickTop → имена (только top-N строк).
func RenderSubscriptionLinesFromCandidates(ctx context.Context, passed []scoredLine, topN, maxRU int, bindIface string, skipRename, skipGeo bool) []string {
	_, topNLines, _ := pickSortAndRenameAll(ctx, passed, topN, maxRU, bindIface, skipRename, skipGeo)
	return topNLines
}

// sortScoredForPick: сначала выше Mbps (скачивание), при равенстве — ниже задержка IP-проверки.
func sortScoredForPick(s []scoredLine) {
	sort.Slice(s, func(i, j int) bool {
		if s[i].mbps != s[j].mbps {
			return s[i].mbps > s[j].mbps
		}
		return s[i].ms < s[j].ms
	})
}
