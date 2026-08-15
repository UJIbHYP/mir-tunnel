package main

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
)

var (
	appDebug         bool
	resolvedLogPath  string // absolute path for /health/log download
	logDownloadToken string
)

func debugf(format string, args ...any) {
	if !appDebug {
		return
	}
	log.Printf("[debug] "+format, args...)
}

// initLogging opens optional log file (append). If debug and no path, uses configDir/proxy_parser_raw.log.
// Stderr always receives a copy when a file is used.
func initLogging(configDir string, cfg *fileConfig, debugCLI bool, logFileFlag string) (cleanup func(), err error) {
	cleanup = func() {}
	appDebug = cfg.Debug || debugCLI

	logPath := strings.TrimSpace(logFileFlag)
	if logPath == "" {
		logPath = strings.TrimSpace(cfg.LogFile)
	}
	if logPath != "" && !filepath.IsAbs(logPath) {
		logPath = filepath.Join(configDir, logPath)
	}
	if logPath == "" && appDebug {
		logPath = filepath.Join(configDir, "proxy_parser_raw.log")
	}
	logDownloadToken = strings.TrimSpace(cfg.LogDownloadToken)

	if logPath == "" {
		log.SetFlags(log.LstdFlags | log.Lmicroseconds)
		return cleanup, nil
	}

	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	resolvedLogPath, _ = filepath.Abs(logPath)
	log.SetOutput(io.MultiWriter(os.Stderr, f))
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	log.Printf("logging to %s (debug=%v)", resolvedLogPath, appDebug)

	return func() { _ = f.Close() }, nil
}
