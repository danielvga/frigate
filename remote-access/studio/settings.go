package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Settings is persisted per user in the OS config folder.
type Settings struct {
	DataDir string `json:"data_dir"`
}

func settingsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "Comodoro Studio", "settings.json")
}

func loadSettings() Settings {
	var s Settings
	data, err := os.ReadFile(settingsPath())
	if err == nil {
		_ = json.Unmarshal(data, &s)
	}
	return s
}

func saveSettings(s Settings) error {
	p := settingsPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(s, "", "  ")
	return os.WriteFile(p, data, 0o600)
}

// suggestedDataDir proposes where recordings go on first run: an existing
// "comodoro-teste" kit next to the app, otherwise ~/Comodoro.
func suggestedDataDir() string {
	if exe, err := os.Executable(); err == nil {
		// .../Comodoro Studio.app/Contents/MacOS/comodoro-studio -> folder holding the .app
		dir := filepath.Dir(exe)
		for i := 0; i < 4; i++ {
			candidate := filepath.Join(dir, "comodoro-teste")
			if _, err := os.Stat(filepath.Join(candidate, "docker-compose.yml")); err == nil {
				return candidate
			}
			dir = filepath.Dir(dir)
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Comodoro")
}
