// Command comodoro-studio is the desktop helper for Comodoro Monitoramento:
// it runs the local recorder (Frigate in Docker), finds cameras on the
// network, adds them, and turns on remote access through the VPS.
package main

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

const listenAddr = "127.0.0.1:47800"

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}

func setupLog() {
	dir := filepath.Dir(settingsPath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "studio.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err == nil {
		log.SetOutput(f)
	}
}

func main() {
	setupLog()
	url := "http://" + listenAddr + "/"

	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		var opErr *net.OpError
		if errors.As(err, &opErr) {
			// Already running: just bring the window back.
			openBrowser(url)
			return
		}
		log.Fatal(err)
	}

	app := NewApp()
	srv := &http.Server{Handler: app.Handler(), ReadHeaderTimeout: 10 * time.Second}
	if os.Getenv("COMODORO_NO_BROWSER") == "" {
		go func() {
			time.Sleep(300 * time.Millisecond)
			openBrowser(url)
		}()
	}
	fmt.Println("Comodoro Studio em", url)
	log.Printf("listening on %s", url)
	log.Fatal(srv.Serve(ln))
}
