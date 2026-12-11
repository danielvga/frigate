package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/danielvga/frigate/remote-access/studio/onvif"
)

//go:embed web
var webFiles embed.FS

// App holds the state behind the local web UI.
type App struct {
	mu       sync.Mutex
	settings Settings
	job      Job
}

// NewApp loads saved settings.
func NewApp() *App {
	return &App{settings: loadSettings()}
}

func (a *App) stack() (*Stack, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.settings.DataDir == "" {
		return nil, false
	}
	return &Stack{Dir: a.settings.DataDir}, true
}

// Handler returns the UI and JSON API routes.
func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(webFiles, "web")
	mux.Handle("GET /", http.FileServerFS(sub))
	mux.HandleFunc("GET /api/status", a.handleStatus)
	mux.HandleFunc("POST /api/folder", a.handleFolder)
	mux.HandleFunc("POST /api/choose-folder", a.handleChooseFolder)
	mux.HandleFunc("POST /api/start", a.handleStart)
	mux.HandleFunc("POST /api/stop", a.handleStop)
	mux.HandleFunc("POST /api/discover", a.handleDiscover)
	mux.HandleFunc("POST /api/inspect", a.handleInspect)
	mux.HandleFunc("POST /api/cameras", a.handleAddCamera)
	mux.HandleFunc("POST /api/cameras/remove", a.handleRemoveCamera)
	mux.HandleFunc("GET /api/remote", a.handleGetRemote)
	mux.HandleFunc("POST /api/remote", a.handleSaveRemote)
	mux.HandleFunc("POST /api/quit", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]bool{"ok": true})
		// Recording keeps running in Docker; only the Studio window closes.
		go func() {
			time.Sleep(200 * time.Millisecond)
			os.Exit(0)
		}()
	})
	return guard(mux)
}

// guard blocks DNS rebinding (unexpected Host) and cross-site requests
// (POST without our custom header), since this API controls Docker.
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if host != "127.0.0.1" && host != "localhost" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Header.Get("X-Comodoro") != "1" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func readJSON(r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20)).Decode(v)
}

// lanIP returns this computer's first private IPv4 address.
func lanIP() string {
	for _, ip := range localIPv4s() {
		if ip.IsPrivate() {
			return ip.String()
		}
	}
	return ""
}

func localIPv4s() []net.IP {
	var ips []net.IP
	ifaces, _ := net.Interfaces()
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
				ips = append(ips, n.IP.To4())
			}
		}
	}
	return ips
}

type status struct {
	OS              string   `json:"os"`
	DataDir         string   `json:"data_dir"`
	SuggestedDir    string   `json:"suggested_dir"`
	DockerInstalled bool     `json:"docker_installed"`
	DockerRunning   bool     `json:"docker_running"`
	FrigateRunning  bool     `json:"frigate_running"`
	TunnelRunning   bool     `json:"tunnel_running"`
	RemoteEnabled   bool     `json:"remote_enabled"`
	LocalURL        string   `json:"local_url"`
	LanURL          string   `json:"lan_url"`
	RemoteURL       string   `json:"remote_url"`
	AdminPassword   string   `json:"admin_password"`
	Cameras         []string `json:"cameras"`
	Job             JobView  `json:"job"`
}

func (a *App) handleStatus(w http.ResponseWriter, _ *http.Request) {
	st := status{OS: runtime.GOOS, SuggestedDir: suggestedDataDir(), LocalURL: "http://localhost:8971", Job: a.job.Snapshot()}
	if ip := lanIP(); ip != "" {
		st.LanURL = "http://" + ip + ":8971"
	}
	s, ok := a.stack()
	if !ok {
		writeJSON(w, st)
		return
	}
	st.DataDir = s.Dir
	st.Cameras, _ = ListCameras(s.ConfigPath())
	remote := LoadRemote(s.EnvPath())
	st.RemoteEnabled = remote.Enabled
	if remote.Enabled && remote.ClientID != "" {
		st.RemoteURL = "https://" + remote.VPSHost + "/" + remote.ClientID + "/"
	}
	st.DockerInstalled, st.DockerRunning = s.DockerState()
	if st.DockerRunning {
		st.FrigateRunning = s.ContainerRunning(frigateContainer)
		st.TunnelRunning = s.ContainerRunning(tunnelContainer)
		if st.FrigateRunning {
			st.AdminPassword = s.AdminPassword()
		}
	}
	writeJSON(w, st)
}

func (a *App) handleFolder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.Path) == "" {
		writeError(w, http.StatusBadRequest, "informe a pasta")
		return
	}
	dir, err := filepath.Abs(strings.TrimSpace(req.Path))
	if err != nil {
		writeError(w, http.StatusBadRequest, "pasta inválida")
		return
	}
	s := &Stack{Dir: dir}
	if err := s.Prepare(); err != nil {
		log.Printf("prepare %s: %v", dir, err)
		writeError(w, http.StatusBadRequest, "não foi possível usar essa pasta (o HD está conectado?)")
		return
	}
	a.mu.Lock()
	a.settings.DataDir = dir
	err = saveSettings(a.settings)
	a.mu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "não foi possível salvar a configuração")
		return
	}
	writeJSON(w, map[string]string{"data_dir": dir})
}

// handleChooseFolder opens the native macOS folder picker.
func (a *App) handleChooseFolder(w http.ResponseWriter, r *http.Request) {
	if runtime.GOOS != "darwin" {
		writeError(w, http.StatusNotImplemented, "digite o caminho da pasta")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "osascript", "-e",
		`POSIX path of (choose folder with prompt "Onde o Comodoro Studio deve guardar as gravações?")`).Output()
	if err != nil {
		writeJSON(w, map[string]string{"path": ""})
		return
	}
	writeJSON(w, map[string]string{"path": strings.TrimRight(strings.TrimSpace(string(out)), "/")})
}

func (a *App) upArgs(s *Stack) []string {
	if LoadRemote(s.EnvPath()).Enabled {
		return []string{"compose", "--profile", "remoto", "up", "-d", "--remove-orphans"}
	}
	return []string{"compose", "up", "-d", "--remove-orphans"}
}

func (a *App) handleStart(w http.ResponseWriter, _ *http.Request) {
	s, ok := a.stack()
	if !ok {
		writeError(w, http.StatusBadRequest, "escolha a pasta das gravações primeiro")
		return
	}
	if err := s.Prepare(); err != nil {
		writeError(w, http.StatusBadRequest, "pasta das gravações indisponível (o HD está conectado?)")
		return
	}
	if !LoadRemote(s.EnvPath()).Enabled {
		// Make sure a previously enabled tunnel stops too.
		_ = s.docker(context.Background(), "rm", "-f", tunnelContainer).Run()
	}
	if err := a.job.Start("Ligando a gravação", s.docker(context.Background(), a.upArgs(s)...)); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (a *App) handleStop(w http.ResponseWriter, _ *http.Request) {
	s, ok := a.stack()
	if !ok {
		writeError(w, http.StatusBadRequest, "nada para parar")
		return
	}
	if err := a.job.Start("Desligando", s.docker(context.Background(), "compose", "--profile", "remoto", "down")); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (a *App) handleDiscover(w http.ResponseWriter, r *http.Request) {
	devices, err := onvif.Discover(r.Context(), 4*time.Second)
	if err != nil {
		log.Printf("discover: %v", err)
		writeError(w, http.StatusInternalServerError, "não foi possível procurar câmeras nesta rede")
		return
	}
	type item struct {
		onvif.Device
		XAddr string `json:"xaddr"`
	}
	out := make([]item, 0, len(devices))
	for _, d := range devices {
		out = append(out, item{Device: d, XAddr: d.PreferredXAddr()})
	}
	writeJSON(w, out)
}

func (a *App) handleInspect(w http.ResponseWriter, r *http.Request) {
	var req struct {
		XAddr    string `json:"xaddr"`
		Host     string `json:"host"` // manual entry: IP or IP:port
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "pedido inválido")
		return
	}
	xaddr := req.XAddr
	if xaddr == "" {
		host := strings.TrimSpace(req.Host)
		if host == "" {
			writeError(w, http.StatusBadRequest, "informe o IP da câmera")
			return
		}
		xaddr = "http://" + host + "/onvif/device_service"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	info, err := onvif.NewClient(xaddr, req.Username, req.Password).Inspect(ctx)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, onvif.ErrUnauthorized) {
			status = http.StatusUnauthorized
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, info)
}

func (a *App) restartFrigate(s *Stack, label string) {
	if s.ContainerRunning(frigateContainer) {
		if err := a.job.Start(label, s.docker(context.Background(), "compose", "restart", "frigate")); err != nil {
			log.Printf("restart: %v", err)
		}
	}
}

func (a *App) handleAddCamera(w http.ResponseWriter, r *http.Request) {
	s, ok := a.stack()
	if !ok {
		writeError(w, http.StatusBadRequest, "escolha a pasta das gravações primeiro")
		return
	}
	var req NewCamera
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "pedido inválido")
		return
	}
	if err := s.Prepare(); err != nil {
		writeError(w, http.StatusBadRequest, "pasta das gravações indisponível")
		return
	}
	name, err := AddCamera(s.ConfigPath(), req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.restartFrigate(s, "Aplicando a nova câmera")
	writeJSON(w, map[string]string{"name": name})
}

func (a *App) handleRemoveCamera(w http.ResponseWriter, r *http.Request) {
	s, ok := a.stack()
	if !ok {
		writeError(w, http.StatusBadRequest, "nenhuma pasta configurada")
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &req); err != nil || !cameraNameRe.MatchString(req.Name) {
		writeError(w, http.StatusBadRequest, "câmera inválida")
		return
	}
	if err := RemoveCamera(s.ConfigPath(), req.Name); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.restartFrigate(s, "Removendo a câmera")
	writeJSON(w, map[string]bool{"ok": true})
}

func (a *App) handleGetRemote(w http.ResponseWriter, _ *http.Request) {
	s, ok := a.stack()
	if !ok {
		writeJSON(w, RemoteSettings{VPSHost: defaultVPSHost})
		return
	}
	r := LoadRemote(s.EnvPath())
	// Never send secrets back to the page, only whether they are set.
	if r.FRPToken != "" {
		r.FRPToken = keepSecret
	}
	if r.ClientToken != "" {
		r.ClientToken = keepSecret
	}
	writeJSON(w, r)
}

const keepSecret = "********"

func (a *App) handleSaveRemote(w http.ResponseWriter, r *http.Request) {
	s, ok := a.stack()
	if !ok {
		writeError(w, http.StatusBadRequest, "escolha a pasta das gravações primeiro")
		return
	}
	var req RemoteSettings
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "pedido inválido")
		return
	}
	current := LoadRemote(s.EnvPath())
	if req.FRPToken == keepSecret {
		req.FRPToken = current.FRPToken
	}
	if req.ClientToken == keepSecret {
		req.ClientToken = current.ClientToken
	}
	if err := s.Prepare(); err != nil {
		writeError(w, http.StatusBadRequest, "pasta das gravações indisponível")
		return
	}
	if err := SaveRemote(s.EnvPath(), req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.ContainerRunning(frigateContainer) {
		var cmd *exec.Cmd
		if req.Enabled {
			cmd = s.docker(context.Background(), "compose", "--profile", "remoto", "up", "-d", "tunnel")
		} else {
			cmd = s.docker(context.Background(), "rm", "-f", tunnelContainer)
		}
		_ = a.job.Start("Atualizando o acesso remoto", cmd)
	}
	writeJSON(w, map[string]bool{"ok": true})
}
