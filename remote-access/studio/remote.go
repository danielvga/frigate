package main

import (
	"bufio"
	"errors"
	"os"
	"regexp"
	"strings"
)

// RemoteSettings are the tunnel values kept in the data folder's .env file.
type RemoteSettings struct {
	VPSHost     string `json:"vps_host"`
	ClientID    string `json:"client_id"`
	FRPToken    string `json:"frp_token"`
	ClientToken string `json:"client_token"`
	Enabled     bool   `json:"enabled"`
}

const defaultVPSHost = "monitoramento.codex.app.br"

var clientIDRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{1,30}[a-z0-9])?$`)

func readEnv(path string) map[string]string {
	env := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return env
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			env[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return env
}

// LoadRemote reads the tunnel settings, with defaults for a fresh install.
func LoadRemote(envPath string) RemoteSettings {
	env := readEnv(envPath)
	r := RemoteSettings{
		VPSHost:     env["VPS_HOST"],
		ClientID:    env["CLIENT_ID"],
		FRPToken:    env["FRP_TOKEN"],
		ClientToken: env["CLIENT_TOKEN"],
		Enabled:     env["COMODORO_REMOTO"] == "1",
	}
	if r.VPSHost == "" {
		r.VPSHost = defaultVPSHost
	}
	return r
}

var envValueRe = regexp.MustCompile(`^[A-Za-z0-9._:@/+=-]*$`)

// SaveRemote validates and writes the .env file used by the tunnel.
func SaveRemote(envPath string, r RemoteSettings) error {
	r.VPSHost = strings.TrimSpace(r.VPSHost)
	r.ClientID = strings.ToLower(strings.TrimSpace(r.ClientID))
	r.FRPToken = strings.TrimSpace(r.FRPToken)
	r.ClientToken = strings.TrimSpace(r.ClientToken)
	if r.Enabled {
		if r.VPSHost == "" || r.FRPToken == "" || r.ClientToken == "" {
			return errors.New("preencha todos os campos do acesso remoto")
		}
		if !clientIDRe.MatchString(r.ClientID) {
			return errors.New("nome da loja: use 3 a 32 letras minúsculas, números ou hífen")
		}
	}
	for _, v := range []string{r.VPSHost, r.ClientID, r.FRPToken, r.ClientToken} {
		if !envValueRe.MatchString(v) {
			return errors.New("os campos não podem ter espaços nem caracteres especiais")
		}
	}
	enabled := "0"
	if r.Enabled {
		enabled = "1"
	}
	content := "# Gerado pelo Comodoro Studio\n" +
		"VPS_HOST=" + r.VPSHost + "\n" +
		"CLIENT_ID=" + r.ClientID + "\n" +
		"FRP_TOKEN=" + r.FRPToken + "\n" +
		"CLIENT_TOKEN=" + r.ClientToken + "\n" +
		"COMODORO_REMOTO=" + enabled + "\n"
	return os.WriteFile(envPath, []byte(content), 0o600)
}
