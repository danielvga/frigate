package main

import (
	"encoding/json"
	"html"
	"log"
	"net"
	"net/http"
	"strings"
)

// Server implements the frps HTTP plugin protocol and the endpoints Caddy
// calls (on-demand TLS "ask" and forward_auth).
type Server struct {
	store  *Store
	domain string // base domain, e.g. "example.com"
}

type pluginRequest struct {
	Op      string          `json:"op"`
	Content json.RawMessage `json:"content"`
}

type pluginResponse struct {
	Reject       bool   `json:"reject"`
	RejectReason string `json:"reject_reason,omitempty"`
	Unchange     bool   `json:"unchange"`
}

type loginContent struct {
	User  string            `json:"user"`
	Metas map[string]string `json:"metas"`
	// ClientAddress is the public address the store connects from.
	ClientAddress string `json:"client_address"`
}

type userInfo struct {
	User string `json:"user"`
}

type newProxyContent struct {
	User          userInfo `json:"user"`
	ProxyName     string   `json:"proxy_name"`
	ProxyType     string   `json:"proxy_type"`
	Subdomain     string   `json:"subdomain"`
	CustomDomains []string `json:"custom_domains"`
}

type pingContent struct {
	User userInfo `json:"user"`
}

// Handler returns the HTTP routes of the service.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /frp/handler", s.handleFrp)
	mux.HandleFunc("GET /caddy/ask", s.handleAsk)
	mux.HandleFunc("GET /caddy/check", s.handleCheck)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	return mux
}

func (s *Server) refresh() {
	if err := s.store.Refresh(); err != nil {
		log.Printf("clients file not reloaded, keeping last good version: %v", err)
	}
}

func (s *Server) handleFrp(w http.ResponseWriter, r *http.Request) {
	s.refresh()

	var req pluginRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	var resp pluginResponse
	switch req.Op {
	case "Login":
		resp = s.login(req.Content)
	case "NewProxy":
		resp = s.newProxy(req.Content)
	case "Ping":
		resp = s.ping(req.Content)
	default:
		resp = pluginResponse{Unchange: true}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func reject(reason string) pluginResponse {
	return pluginResponse{Reject: true, RejectReason: reason}
}

func (s *Server) login(raw json.RawMessage) pluginResponse {
	var c loginContent
	if err := json.Unmarshal(raw, &c); err != nil {
		return reject("invalid login payload")
	}
	if !s.store.Authenticate(c.User, c.Metas["token"]) {
		log.Printf("login rejected for client %q from %s", c.User, c.ClientAddress)
		return reject("invalid client or inactive subscription")
	}
	log.Printf("client %q connected from %s", c.User, c.ClientAddress)
	return pluginResponse{Unchange: true}
}

func (s *Server) newProxy(raw json.RawMessage) pluginResponse {
	var c newProxyContent
	if err := json.Unmarshal(raw, &c); err != nil {
		return reject("invalid proxy payload")
	}
	if !s.store.IsActive(c.User.User) {
		return reject("inactive subscription")
	}
	// A store may only publish plain HTTP on its own subdomain, so one
	// customer can never take over another customer's address.
	if c.ProxyType != "http" {
		return reject("only http proxies are allowed")
	}
	if c.Subdomain != c.User.User || len(c.CustomDomains) > 0 {
		return reject("subdomain must match the client id")
	}
	return pluginResponse{Unchange: true}
}

func (s *Server) ping(raw json.RawMessage) pluginResponse {
	var c pingContent
	if err := json.Unmarshal(raw, &c); err != nil {
		return reject("invalid ping payload")
	}
	if !s.store.IsActive(c.User.User) {
		return reject("inactive subscription")
	}
	return pluginResponse{Unchange: true}
}

// clientFromHost maps "loja1.example.com[:443]" to "loja1".
func (s *Server) clientFromHost(host string) (string, bool) {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	suffix := "." + s.domain
	if !strings.HasSuffix(host, suffix) {
		return "", false
	}
	id := strings.TrimSuffix(host, suffix)
	if !clientIDPattern.MatchString(id) {
		return "", false
	}
	return id, true
}

// handleAsk tells Caddy whether it may obtain a certificate for a domain.
func (s *Server) handleAsk(w http.ResponseWriter, r *http.Request) {
	s.refresh()
	id, ok := s.clientFromHost(r.URL.Query().Get("domain"))
	if !ok {
		http.Error(w, "unknown domain", http.StatusNotFound)
		return
	}
	if _, exists := s.store.Get(id); !exists {
		http.Error(w, "unknown client", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// handleCheck runs on every remote request (Caddy forward_auth), so a
// suspended subscription is blocked immediately.
func (s *Server) handleCheck(w http.ResponseWriter, r *http.Request) {
	s.refresh()
	host := r.Header.Get("X-Forwarded-Host")
	if host == "" {
		host = r.Host
	}
	id, ok := s.clientFromHost(host)
	if !ok {
		http.Error(w, "unknown domain", http.StatusNotFound)
		return
	}
	if !s.store.IsActive(id) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte("<!doctype html><meta charset=utf-8><title>Acesso suspenso</title>" +
			"<h1>Acesso remoto suspenso</h1><p>A assinatura de " + html.EscapeString(id) +
			" não está ativa. Entre em contato com o suporte.</p>"))
		return
	}
	w.WriteHeader(http.StatusOK)
}
