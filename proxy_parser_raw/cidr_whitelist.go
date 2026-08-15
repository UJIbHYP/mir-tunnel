package main

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"sort"
	"strings"
)

const cidrCacheMagic = 0x43494452 // "CIDR"
const cidrCacheVersion = 1

type cidrRange struct {
	start, end uint32
}

type cidrWhitelist struct {
	ranges []cidrRange
}

func loadCIDRWhitelist(path string) (*cidrWhitelist, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, fmt.Errorf("empty cidr whitelist path")
	}
	if wl, err := loadCIDRWhitelistBin(path); err == nil {
		return wl, nil
	}
	return loadCIDRWhitelistText(path)
}

func loadCIDRWhitelistText(path string) (*cidrWhitelist, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open cidr whitelist %s: %w", path, err)
	}
	defer f.Close()

	var ranges []cidrRange
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		_, ipNet, err := net.ParseCIDR(line)
		if err != nil {
			continue
		}
		start, end := cidrToRange(ipNet)
		if start != 0 || end != 0 {
			ranges = append(ranges, cidrRange{start: start, end: end})
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read cidr whitelist %s: %w", path, err)
	}
	sort.Slice(ranges, func(i, j int) bool {
		return ranges[i].start < ranges[j].start
	})
	ranges = mergeRanges(ranges)
	wl := &cidrWhitelist{ranges: ranges}
	saveCIDRWhitelistBin(path, wl)
	return wl, nil
}

func loadCIDRWhitelistBin(path string) (*cidrWhitelist, error) {
	binPath := path + ".bin"
	srcInfo, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	binInfo, err := os.Stat(binPath)
	if err != nil {
		return nil, err
	}
	if binInfo.ModTime().Before(srcInfo.ModTime()) {
		return nil, fmt.Errorf("bin cache outdated")
	}
	f, err := os.Open(binPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var magic uint32
	var version uint32
	var count uint32
	if err := binary.Read(f, binary.LittleEndian, &magic); err != nil {
		return nil, err
	}
	if err := binary.Read(f, binary.LittleEndian, &version); err != nil {
		return nil, err
	}
	if err := binary.Read(f, binary.LittleEndian, &count); err != nil {
		return nil, err
	}
	if magic != cidrCacheMagic || version != cidrCacheVersion {
		return nil, fmt.Errorf("bad bin cache header")
	}
	ranges := make([]cidrRange, count)
	buf := make([]byte, 8*count)
	if _, err := io.ReadFull(f, buf); err != nil {
		return nil, err
	}
	for i := uint32(0); i < count; i++ {
		ranges[i] = cidrRange{
			start: binary.LittleEndian.Uint32(buf[i*8:]),
			end:   binary.LittleEndian.Uint32(buf[i*8+4:]),
		}
	}
	return &cidrWhitelist{ranges: ranges}, nil
}

func saveCIDRWhitelistBin(srcPath string, wl *cidrWhitelist) {
	if wl == nil || len(wl.ranges) == 0 {
		return
	}
	binPath := srcPath + ".bin"
	f, err := os.Create(binPath)
	if err != nil {
		return
	}
	defer f.Close()
	binary.Write(f, binary.LittleEndian, uint32(cidrCacheMagic))
	binary.Write(f, binary.LittleEndian, uint32(cidrCacheVersion))
	binary.Write(f, binary.LittleEndian, uint32(len(wl.ranges)))
	for _, r := range wl.ranges {
		binary.Write(f, binary.LittleEndian, r.start)
		binary.Write(f, binary.LittleEndian, r.end)
	}
}

func mergeRanges(ranges []cidrRange) []cidrRange {
	if len(ranges) <= 1 {
		return ranges
	}
	merged := make([]cidrRange, 0, len(ranges))
	cur := ranges[0]
	for i := 1; i < len(ranges); i++ {
		if ranges[i].start <= cur.end+1 {
			if ranges[i].end > cur.end {
				cur.end = ranges[i].end
			}
		} else {
			merged = append(merged, cur)
			cur = ranges[i]
		}
	}
	merged = append(merged, cur)
	return merged
}

func cidrToRange(n *net.IPNet) (uint32, uint32) {
	ip := n.IP.To4()
	if ip == nil {
		return 0, 0
	}
	start := ipToUint32(ip)
	mask := uint32(n.Mask[0])<<24 | uint32(n.Mask[1])<<16 | uint32(n.Mask[2])<<8 | uint32(n.Mask[3])
	end := start | ^mask
	return start, end
}

func ipToUint32(ip net.IP) uint32 {
	ip = ip.To4()
	if ip == nil {
		return 0
	}
	return uint32(ip[0])<<24 | uint32(ip[1])<<16 | uint32(ip[2])<<8 | uint32(ip[3])
}

func (w *cidrWhitelist) contains(ip net.IP) bool {
	if w == nil || len(w.ranges) == 0 {
		return false
	}
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	v := ipToUint32(ip4)
	i := sort.Search(len(w.ranges), func(i int) bool {
		return w.ranges[i].end >= v
	})
	return i < len(w.ranges) && w.ranges[i].start <= v
}

func (w *cidrWhitelist) containsIPString(ipStr string) bool {
	if w == nil || len(w.ranges) == 0 {
		return false
	}
	v, ok := parseIPToUint32(ipStr)
	if !ok {
		return false
	}
	i := sort.Search(len(w.ranges), func(i int) bool {
		return w.ranges[i].end >= v
	})
	return i < len(w.ranges) && w.ranges[i].start <= v
}

func parseIPToUint32(s string) (uint32, bool) {
	var a, b, c, d uint32
	var n int
	for i := 0; i < len(s) && n < 4; i++ {
		ch := s[i]
		if ch == '.' {
			n++
			continue
		}
		if ch < '0' || ch > '9' {
			return 0, false
		}
		switch n {
		case 0:
			a = a*10 + uint32(ch-'0')
			if a > 255 {
				return 0, false
			}
		case 1:
			b = b*10 + uint32(ch-'0')
			if b > 255 {
				return 0, false
			}
		case 2:
			c = c*10 + uint32(ch-'0')
			if c > 255 {
				return 0, false
			}
		case 3:
			d = d*10 + uint32(ch-'0')
			if d > 255 {
				return 0, false
			}
		}
	}
	if n != 3 {
		return 0, false
	}
	return (a << 24) | (b << 16) | (c << 8) | d, true
}

func (w *cidrWhitelist) len() int {
	if w == nil {
		return 0
	}
	return len(w.ranges)
}
