package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const goodToken = "secret-token-loja1"

func writeClients(t *testing.T, path string, clients []Client) {
	t.Helper()
	data, err := json.Marshal(clientsFile{Clients: clients})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func newTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "clients.json")
	writeClients(t, path, []Client{
		{ID: "loja1", TokenSHA256: HashToken(goodToken), Active: true},
		{ID: "loja2", TokenSHA256: HashToken("other"), Active: false},
	})
	store, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	return &Server{store: store, domain: "example.com"}, path
}

func callPlugin(t *testing.T, s *Server, op string, content any) pluginResponse {
	t.Helper()
	raw, _ := json.Marshal(content)
	body, _ := json.Marshal(map[string]any{"version": "0.1.0", "op": op, "content": json.RawMessage(raw)})
	req := httptest.NewRequest(http.MethodPost, "/frp/handler?op="+op, strings.NewReader(string(body)))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var resp pluginResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func login(user, token string) map[string]any {
	return map[string]any{"user": user, "metas": map[string]string{"token": token}, "client_address": "1.2.3.4:5555"}
}

func TestLogin(t *testing.T) {
	s, _ := newTestServer(t)
	cases := []struct {
		name, user, token string
		reject            bool
	}{
		{"valid", "loja1", goodToken, false},
		{"wrong token", "loja1", "nope", true},
		{"empty token", "loja1", "", true},
		{"unknown client", "loja9", goodToken, true},
		{"inactive client", "loja2", "other", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := callPlugin(t, s, "Login", login(tc.user, tc.token)); got.Reject != tc.reject {
				t.Fatalf("reject = %v, want %v (%s)", got.Reject, tc.reject, got.RejectReason)
			}
		})
	}
}

func proxy(user, typ, sub string, custom []string) map[string]any {
	return map[string]any{
		"user":           map[string]any{"user": user},
		"proxy_name":     user + ".web",
		"proxy_type":     typ,
		"subdomain":      sub,
		"custom_domains": custom,
	}
}

func TestNewProxy(t *testing.T) {
	s, _ := newTestServer(t)
	cases := []struct {
		name    string
		content map[string]any
		reject  bool
	}{
		{"own subdomain", proxy("loja1", "http", "loja1", nil), false},
		{"other store's subdomain", proxy("loja1", "http", "loja2", nil), true},
		{"custom domain", proxy("loja1", "http", "loja1", []string{"evil.com"}), true},
		{"tcp proxy", proxy("loja1", "tcp", "", nil), true},
		{"inactive", proxy("loja2", "http", "loja2", nil), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := callPlugin(t, s, "NewProxy", tc.content); got.Reject != tc.reject {
				t.Fatalf("reject = %v, want %v (%s)", got.Reject, tc.reject, got.RejectReason)
			}
		})
	}
}

func TestSuspensionIsPickedUpWithoutRestart(t *testing.T) {
	s, path := newTestServer(t)
	if callPlugin(t, s, "Ping", map[string]any{"user": map[string]any{"user": "loja1"}}).Reject {
		t.Fatal("active client ping rejected")
	}

	// Make sure the new mtime differs even on coarse filesystems.
	time.Sleep(10 * time.Millisecond)
	writeClients(t, path, []Client{{ID: "loja1", TokenSHA256: HashToken(goodToken), Active: false}})
	later := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(path, later, later)

	if !callPlugin(t, s, "Ping", map[string]any{"user": map[string]any{"user": "loja1"}}).Reject {
		t.Fatal("suspended client ping accepted")
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/caddy/check", nil)
	req.Header.Set("X-Forwarded-Host", "loja1.example.com")
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("check status %d, want 402", rec.Code)
	}
}

func TestBrokenFileKeepsLastGoodList(t *testing.T) {
	s, path := newTestServer(t)
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(path, later, later)
	if callPlugin(t, s, "Login", login("loja1", goodToken)).Reject {
		t.Fatal("valid login rejected after broken reload")
	}
}

func TestCaddyEndpoints(t *testing.T) {
	s, _ := newTestServer(t)
	cases := []struct {
		path, host string
		want       int
	}{
		{"/caddy/ask?domain=loja1.example.com", "", http.StatusOK},
		{"/caddy/ask?domain=loja2.example.com", "", http.StatusOK},
		{"/caddy/ask?domain=loja9.example.com", "", http.StatusNotFound},
		{"/caddy/ask?domain=loja1.evil.com", "", http.StatusNotFound},
		{"/caddy/ask?domain=a.loja1.example.com", "", http.StatusNotFound},
		{"/caddy/check", "loja1.example.com:443", http.StatusOK},
		{"/caddy/check", "LOJA1.example.com", http.StatusOK},
		{"/caddy/check", "loja2.example.com", http.StatusPaymentRequired},
		{"/caddy/check", "example.com", http.StatusNotFound},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		if tc.host != "" {
			req.Header.Set("X-Forwarded-Host", tc.host)
		}
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s host=%q: status %d, want %d", tc.path, tc.host, rec.Code, tc.want)
		}
	}
}

func TestStoreRejectsInvalidIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clients.json")
	writeClients(t, path, []Client{{ID: "Bad_ID", TokenSHA256: HashToken("x"), Active: true}})
	if _, err := NewStore(path); err == nil {
		t.Fatal("expected error for invalid id")
	}
}
