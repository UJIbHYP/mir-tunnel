package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// IPCRequest входящий запрос от Python клиента.
type IPCRequest struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// IPCResponse ответ Python клиенту.
type IPCResponse struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// IPCHandlerFunc обработчик IPC метода.
type IPCHandlerFunc func(params json.RawMessage) (json.RawMessage, error)

// IPCServer Unix socket IPC сервер.
type IPCServer struct {
	mu       sync.RWMutex
	handlers map[string]IPCHandlerFunc
	listener net.Listener
	sockPath string
}

// NewIPCServer создаёт IPC сервер на Unix socket.
func NewIPCServer(sockPath string) *IPCServer {
	return &IPCServer{
		handlers: make(map[string]IPCHandlerFunc),
		sockPath: sockPath,
	}
}

// Handle регистрирует обработчик для метода.
func (s *IPCServer) Handle(method string, fn IPCHandlerFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handlers[method] = fn
}

// Serve запускает IPC сервер. Блокирующий вызов.
func (s *IPCServer) Serve() error {
	os.Remove(s.sockPath)
	dir := filepath.Dir(s.sockPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}
	ln, err := net.Listen("unix", s.sockPath)
	if err != nil {
		return fmt.Errorf("listen %s: %w", s.sockPath, err)
	}
	s.listener = ln
	log.Printf("ipc: listening on %s", s.sockPath)
	for {
		conn, err := ln.Accept()
		if err != nil {
			if strings.Contains(err.Error(), "use of closed") {
				return nil
			}
			log.Printf("ipc: accept: %v", err)
			continue
		}
		go s.handleConn(conn)
	}
}

// Close закрывает IPC сервер.
func (s *IPCServer) Close() {
	if s.listener != nil {
		s.listener.Close()
	}
	os.Remove(s.sockPath)
}

func (s *IPCServer) handleConn(conn net.Conn) {
	defer conn.Close()
	dec := json.NewDecoder(conn)
	enc := json.NewEncoder(conn)
	for {
		var req IPCRequest
		if err := dec.Decode(&req); err != nil {
			return
		}
		resp := s.dispatch(req)
		if err := enc.Encode(resp); err != nil {
			return
		}
	}
}

func (s *IPCServer) dispatch(req IPCRequest) IPCResponse {
	s.mu.RLock()
	fn, ok := s.handlers[req.Method]
	s.mu.RUnlock()
	if !ok {
		return IPCResponse{OK: false, Error: fmt.Sprintf("unknown method: %s", req.Method)}
	}
	result, err := fn(req.Params)
	if err != nil {
		return IPCResponse{OK: false, Error: err.Error()}
	}
	return IPCResponse{OK: true, Result: result}
}

func defaultIPCSocketPath() string {
	return filepath.Join(os.TempDir(), "proxy_parser_raw.sock")
}

// IPC Ping

func ipcHandlePing(_ json.RawMessage) (json.RawMessage, error) {
	return json.Marshal(map[string]any{"ok": true, "version": "3.0-ipc"})
}

// IPC ParseLine

type parseLineParams struct {
	URL string `json:"url"`
}

type parseLineResult struct {
	Protocol string            `json:"protocol"`
	Host     string            `json:"host"`
	Port     string            `json:"port"`
	UUID     string            `json:"uuid"`
	Name     string            `json:"name"`
	Params   map[string]string `json:"params"`
	IP       string            `json:"ip,omitempty"`
}

func ipcHandleParseLine(params json.RawMessage) (json.RawMessage, error) {
	var p parseLineParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	v := parseProxyURI(p.URL)
	if v == nil {
		return nil, fmt.Errorf("failed to parse: %s", p.URL)
	}
	return json.Marshal(parseLineResult{
		Protocol: v.Scheme, Host: v.Host, Port: v.Port, UUID: v.UUID,
		Name: v.Name, Params: parseQuery(v.Params), IP: v.IP,
	})
}

// IPC BuildOutbound

type buildOutboundParams struct {
	URL string `json:"url"`
	Tag string `json:"tag"`
}

func ipcHandleBuildOutbound(params json.RawMessage) (json.RawMessage, error) {
	var p buildOutboundParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	v := parseProxyURI(p.URL)
	if v == nil {
		return nil, fmt.Errorf("failed to parse: %s", p.URL)
	}
	ob, err := proxyToSingboxOutbound(v, p.Tag)
	if err != nil {
		return nil, err
	}
	return json.Marshal(ob)
}

// IPC Resolve

type resolveParams struct {
	Domains []string `json:"domains"`
}

func ipcHandleResolve(params json.RawMessage) (json.RawMessage, error) {
	var p resolveParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	results := make(map[string]string, len(p.Domains))
	for _, domain := range p.Domains {
		domain = strings.TrimSpace(domain)
		if domain == "" {
			continue
		}
		if cached := globalDNS.get(domain); cached != "" {
			results[domain] = cached
			continue
		}
		// Use lookupOne which handles caching
		ip := globalDNS.lookupOne(domain)
		if ip != "" {
			results[domain] = ip
		}
	}
	return json.Marshal(map[string]any{"results": results})
}

// IPC CIDRFilter

type cidrFilterParams struct {
	IPs       []string `json:"ips"`
	Whitelist string   `json:"whitelist"`
}

func ipcHandleCIDRFilter(params json.RawMessage) (json.RawMessage, error) {
	var p cidrFilterParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	wl, err := loadCIDRWhitelist(p.Whitelist)
	if err != nil {
		return nil, fmt.Errorf("load whitelist: %w", err)
	}
	var passed []string
	for _, ip := range p.IPs {
		ip = strings.TrimSpace(ip)
		if ip == "" {
			continue
		}
		if wl.containsIPString(ip) {
			passed = append(passed, ip)
		}
	}
	return json.Marshal(map[string]any{"passed": passed, "skipped": len(p.IPs) - len(passed)})
}

// IPC PickTop

type ipcScoredLineJSON struct {
	Line        string  `json:"line"`
	MS          float64 `json:"ms"`
	Mbps        float64 `json:"mbps"`
	ExitIP      string  `json:"exit_ip"`
	Country     string  `json:"country"`
	CountryCode string  `json:"country_code"`
}

type pickTopParams struct {
	Scored []ipcScoredLineJSON `json:"scored"`
	TopN   int                 `json:"top_n"`
	MaxRU  int                 `json:"max_ru"`
}

func ipcHandlePickTop(params json.RawMessage) (json.RawMessage, error) {
	var p pickTopParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if p.TopN <= 0 {
		p.TopN = 35
	}
	sorted := make([]scoredLine, 0, len(p.Scored))
	for _, s := range p.Scored {
		sorted = append(sorted, scoredLine{
			line: s.Line, ms: s.MS, mbps: s.Mbps,
			exitIP: s.ExitIP, country: s.Country, countryCode: s.CountryCode,
		})
	}
	sortScoredForPick(sorted)
	picked := pickTopWithExitRussiaRule(sorted, p.TopN, p.MaxRU)
	lines := make([]string, 0, len(picked))
	pickedJSON := make([]ipcScoredLineJSON, 0, len(picked))
	for _, s := range picked {
		lines = append(lines, s.line)
		pickedJSON = append(pickedJSON, ipcScoredLineJSON{
			Line: s.line, MS: s.ms, Mbps: s.mbps,
			ExitIP: s.exitIP, Country: s.country, CountryCode: s.countryCode,
		})
	}
	return json.Marshal(map[string]any{"picked": pickedJSON, "lines": lines})
}

// runIPCServer запускает IPC сервер для Python bridge.
func runIPCServer(moduleDir, sockPath string) {
	log.Printf("mir-tunnel: IPC mode — socket=%s module=%s", sockPath, moduleDir)
	srv := NewIPCServer(sockPath)
	srv.Handle("ping", ipcHandlePing)
	srv.Handle("parse_line", ipcHandleParseLine)
	srv.Handle("build_outbound", ipcHandleBuildOutbound)
	srv.Handle("resolve", ipcHandleResolve)
	srv.Handle("cidr_filter", ipcHandleCIDRFilter)
	srv.Handle("pick_top", ipcHandlePickTop)
	if err := srv.Serve(); err != nil {
		log.Fatalf("mir-tunnel IPC: %v", err)
	}
}
