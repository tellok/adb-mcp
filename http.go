package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type mcpHTTP struct {
	bin, allowedOrigin string
	token              [32]byte
	active             chan struct{}
}

func newHTTP(bin, token, origin string) (*mcpHTTP, error) {
	if len(token) < 32 || token != strings.TrimSpace(token) || strings.ContainsAny(token, " \t\r\n") {
		return nil, errors.New("HTTP mode requires ADB_MCP_HTTP_TOKEN (at least 32 non-whitespace characters)")
	}
	if origin != "" {
		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
			return nil, errors.New("ADB_MCP_ALLOWED_ORIGIN must be an exact HTTP(S) origin without a path")
		}
	}
	return &mcpHTTP{bin: bin, allowedOrigin: origin, token: sha256.Sum256([]byte(token)), active: make(chan struct{}, 1)}, nil
}

func (m *mcpHTTP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/mcp" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if origin := r.Header.Get("Origin"); origin != "" {
		if origin != m.allowedOrigin {
			http.Error(w, "Origin not allowed", http.StatusForbidden)
			return
		}
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Add("Vary", "Origin")
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, MCP-Protocol-Version")
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	auth := r.Header.Values("Authorization")
	if len(auth) != 1 || !m.authorized(auth[0]) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="adb-mcp"`)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); typ != "application/json" {
		http.Error(w, "Expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	switch r.Header.Get("MCP-Protocol-Version") {
	case "", "2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25":
	default:
		http.Error(w, "Unsupported MCP protocol version", http.StatusBadRequest)
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10))
	var req request
	if err := decoder.Decode(&req); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "Request too large", http.StatusRequestEntityTooLarge)
			return
		}
		rpcError(w, http.StatusBadRequest, nil, -32700, "parse error")
		return
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		rpcError(w, http.StatusBadRequest, nil, -32600, "invalid request")
		return
	}
	if req.JSONRPC != "2.0" {
		rpcError(w, http.StatusBadRequest, nil, -32600, "invalid request")
		return
	}
	if len(req.ID) == 0 || req.Method == "" {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if req.Method == "tools/call" {
		select {
		case m.active <- struct{}{}:
			defer func() { <-m.active }()
		default:
			w.Header().Set("Retry-After", "1")
			http.Error(w, "Another tool call is running", http.StatusTooManyRequests)
			return
		}
	}
	result, code, message := respond(r.Context(), m.bin, req)
	if code != 0 {
		rpcError(w, http.StatusOK, req.ID, code, message)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(M{"jsonrpc": "2.0", "id": req.ID, "result": result})
}

func (m *mcpHTTP) authorized(header string) bool {
	scheme, value, ok := strings.Cut(header, " ")
	if !ok {
		return false
	}
	actual := sha256.Sum256([]byte(value))
	return strings.EqualFold(scheme, "Bearer") && subtle.ConstantTimeCompare(actual[:], m.token[:]) == 1
}

func rpcError(w http.ResponseWriter, status int, id json.RawMessage, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(M{"jsonrpc": "2.0", "id": id, "error": M{"code": code, "message": message}})
}

func runHTTP() error {
	m, err := newHTTP(binPath(), os.Getenv("ADB_MCP_HTTP_TOKEN"), os.Getenv("ADB_MCP_ALLOWED_ORIGIN"))
	if err != nil {
		return err
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		return errors.New("invalid PORT")
	}
	server := &http.Server{
		Addr:              net.JoinHostPort("", port),
		Handler:           m,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       12 * time.Second,
		WriteTimeout:      55 * time.Second,
		IdleTimeout:       45 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	log.Print("Streamable HTTP listening on ", listener.Addr(), " at /mcp")
	err = server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		<-finished
		return nil
	}
	return err
}
