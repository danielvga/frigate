package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestCameraName(t *testing.T) {
	cases := map[string]string{
		"Câmera Entrada 1": "camera_entrada_1",
		"  Caixa--Frente ": "caixa_frente",
		"Estoque/Fundos":   "estoque_fundos",
		"!!!":              "",
	}
	for in, want := range cases {
		if got := CameraName(in); got != want {
			t.Errorf("CameraName(%q) = %q, want %q", in, got, want)
		}
	}
}

func newConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	s := &Stack{Dir: dir}
	if err := s.Prepare(); err != nil {
		t.Fatal(err)
	}
	return s.ConfigPath()
}

func TestAddAndRemoveCamera(t *testing.T) {
	path := newConfig(t)

	name, err := AddCamera(path, NewCamera{
		Label:     "Entrada",
		RecordURI: "rtsp://admin:pw@192.168.1.50:554/main",
		DetectURI: "rtsp://admin:pw@192.168.1.50:554/sub",
	})
	if err != nil || name != "entrada" {
		t.Fatalf("add: %v %q", err, name)
	}
	if _, err := AddCamera(path, NewCamera{Label: "entrada", RecordURI: "rtsp://x/y"}); err == nil {
		t.Fatal("duplicate camera accepted")
	}
	if _, err := AddCamera(path, NewCamera{Label: "Caixa", RecordURI: "rtsp://admin:pw@192.168.1.51/main"}); err != nil {
		t.Fatal(err)
	}

	data, _ := os.ReadFile(path)
	var cfg map[string]any
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	cams := cfg["cameras"].(map[string]any)
	if _, ok := cams["exemplo"]; ok {
		t.Fatal("placeholder camera not removed")
	}
	streams := cfg["go2rtc"].(map[string]any)["streams"].(map[string]any)
	if streams["entrada"].([]any)[0] != "rtsp://admin:pw@192.168.1.50:554/main" || streams["entrada_sub"] == nil {
		t.Fatalf("streams: %v", streams)
	}
	inputs := cams["caixa"].(map[string]any)["ffmpeg"].(map[string]any)["inputs"].([]any)
	if len(inputs) != 1 || !strings.Contains(inputs[0].(map[string]any)["path"].(string), "127.0.0.1:8554/caixa") {
		t.Fatalf("single-stream inputs: %v", inputs)
	}
	// Record settings from the template must survive the edit.
	if cfg["record"].(map[string]any)["enabled"] != true {
		t.Fatal("record section lost")
	}

	names, _ := ListCameras(path)
	if strings.Join(names, ",") != "entrada,caixa" {
		t.Fatalf("list: %v", names)
	}
	if err := RemoveCamera(path, "entrada"); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if strings.Contains(string(data), "entrada") {
		t.Fatalf("camera not fully removed:\n%s", data)
	}
}

func TestAddCameraRejectsBadInput(t *testing.T) {
	path := newConfig(t)
	if _, err := AddCamera(path, NewCamera{Label: "x", RecordURI: "http://evil"}); err == nil {
		t.Fatal("non-rtsp uri accepted")
	}
	if _, err := AddCamera(path, NewCamera{Label: "***", RecordURI: "rtsp://a/b"}); err == nil {
		t.Fatal("empty name accepted")
	}
}

func TestRemoteSettings(t *testing.T) {
	env := filepath.Join(t.TempDir(), ".env")
	if r := LoadRemote(env); r.VPSHost != defaultVPSHost || r.Enabled {
		t.Fatalf("defaults: %+v", r)
	}
	if err := SaveRemote(env, RemoteSettings{VPSHost: "h", ClientID: "Loja 1", FRPToken: "a", ClientToken: "b", Enabled: true}); err == nil {
		t.Fatal("invalid store name accepted")
	}
	if err := SaveRemote(env, RemoteSettings{VPSHost: "h", ClientID: "loja1", FRPToken: "a\nX=1", ClientToken: "b", Enabled: true}); err == nil {
		t.Fatal("newline injection accepted")
	}
	if err := SaveRemote(env, RemoteSettings{VPSHost: "h", ClientID: "Loja1", FRPToken: "a", ClientToken: "b", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if r := LoadRemote(env); r.ClientID != "loja1" || !r.Enabled || r.ClientToken != "b" {
		t.Fatalf("roundtrip: %+v", r)
	}
}

func TestGuard(t *testing.T) {
	h := guard(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	cases := []struct {
		method, host, header string
		want                 int
	}{
		{"GET", "127.0.0.1:47800", "", 200},
		{"GET", "localhost:47800", "", 200},
		{"GET", "evil.com:47800", "", 403},
		{"POST", "127.0.0.1:47800", "", 403},
		{"POST", "127.0.0.1:47800", "1", 200},
	}
	for _, c := range cases {
		req := httptest.NewRequest(c.method, "/api/start", nil)
		req.Host = c.host
		if c.header != "" {
			req.Header.Set("X-Comodoro", c.header)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s %s header=%q: %d, want %d", c.method, c.host, c.header, rec.Code, c.want)
		}
	}
}
