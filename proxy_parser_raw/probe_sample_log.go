package main

import (
	"context"
	"log"
	"time"
)

// logProbeFailureSample: при 0 passed пишем в основной лог причины (не только debug).
func logProbeFailureSample(cfg *fileConfig, candidates []*Vless, bindIface, xrayPath, singboxBin string, startup, testTO time.Duration, n int) {
	if n <= 0 || len(candidates) == 0 {
		return
	}
	if n > len(candidates) {
		n = len(candidates)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(n)*(startup+testTO+3*time.Second))
	defer cancel()
	log.Printf("mir-tunnel probe: 0 passed — образцы ошибок (bind=%q engine=%s), первые %d узлов:", bindIface, cfg.ProbeEngine, n)
	for i := 0; i < n; i++ {
		v := candidates[i]
		res := runProbeVless(ctx, cfg, xrayPath, singboxBin, v, startup, testTO, bindIface)
		if res.OK {
			log.Printf("mir-tunnel probe sample [%d] OK %s:%s exit=%s", i+1, v.Host, v.Port, res.ExitIP)
			continue
		}
		why := res.Why
		if why == "" {
			why = "(empty)"
		}
		log.Printf("mir-tunnel probe sample [%d] FAIL %s:%s — %s", i+1, v.Host, v.Port, why)
	}
}
