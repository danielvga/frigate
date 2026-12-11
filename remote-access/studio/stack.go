package main

import (
	"bufio"
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

//go:embed stack/docker-compose.yml stack/frpc.toml stack/config.yml
var stackFiles embed.FS

const (
	frigateContainer = "comodoro-frigate"
	tunnelContainer  = "comodoro-tunel"
)

// Stack manages the Docker Compose project in the data folder.
type Stack struct {
	Dir string
}

// Prepare creates the data folder and writes the default files that are
// missing. Existing files are never overwritten.
func (s *Stack) Prepare() error {
	for _, d := range []string{s.Dir, filepath.Join(s.Dir, "config"), filepath.Join(s.Dir, "gravacoes")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	files := map[string]string{
		"stack/docker-compose.yml": "docker-compose.yml",
		"stack/frpc.toml":          "frpc.toml",
		"stack/config.yml":         filepath.Join("config", "config.yml"),
	}
	for src, dst := range files {
		target := filepath.Join(s.Dir, dst)
		if _, err := os.Stat(target); err == nil {
			continue
		}
		data, _ := stackFiles.ReadFile(src)
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func (s *Stack) ConfigPath() string { return filepath.Join(s.Dir, "config", "config.yml") }
func (s *Stack) EnvPath() string    { return filepath.Join(s.Dir, ".env") }

// dockerSearchDirs covers where Docker Desktop, OrbStack and Homebrew put
// the CLI. Apps opened from Finder do not inherit the shell PATH.
func dockerSearchDirs() []string {
	home, _ := os.UserHomeDir()
	dirs := []string{
		"/usr/local/bin",
		"/opt/homebrew/bin",
		filepath.Join(home, ".orbstack", "bin"),
		"/Applications/Docker.app/Contents/Resources/bin",
		"/Applications/OrbStack.app/Contents/MacOS/xbin",
		"/usr/bin",
	}
	if runtime.GOOS == "windows" {
		dirs = append(dirs, `C:\Program Files\Docker\Docker\resources\bin`)
	}
	return dirs
}

func dockerPath() (string, error) {
	if p, err := exec.LookPath("docker"); err == nil {
		return p, nil
	}
	name := "docker"
	if runtime.GOOS == "windows" {
		name = "docker.exe"
	}
	for _, d := range dockerSearchDirs() {
		p := filepath.Join(d, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("docker não encontrado")
}

func dockerEnv() []string {
	path := os.Getenv("PATH")
	for _, d := range dockerSearchDirs() {
		path += string(os.PathListSeparator) + d
	}
	env := os.Environ()
	for i, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			env[i] = "PATH=" + path
			return env
		}
	}
	return append(env, "PATH="+path)
}

func (s *Stack) docker(ctx context.Context, args ...string) *exec.Cmd {
	bin, err := dockerPath()
	if err != nil {
		bin = "docker"
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = s.Dir
	cmd.Env = dockerEnv()
	return cmd
}

// DockerState reports whether the CLI exists and the engine answers.
func (s *Stack) DockerState() (installed, running bool) {
	if _, err := dockerPath(); err != nil {
		return false, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return true, s.docker(ctx, "info", "--format", "{{.ServerVersion}}").Run() == nil
}

// ContainerRunning reports whether a container is up.
func (s *Stack) ContainerRunning(name string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := s.docker(ctx, "inspect", "-f", "{{.State.Running}}", name).Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

var passwordRe = regexp.MustCompile(`Password:\s*(\S+)`)

// AdminPassword returns the last admin password Frigate printed, if any.
func (s *Stack) AdminPassword() string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := s.docker(ctx, "logs", frigateContainer).CombinedOutput()
	if err != nil {
		return ""
	}
	m := passwordRe.FindAllSubmatch(out, -1)
	if len(m) == 0 {
		return ""
	}
	return string(m[len(m)-1][1])
}

// Job runs one long Docker command at a time and keeps its output for the UI.
type Job struct {
	mu      sync.Mutex
	Name    string
	Running bool
	Error   string
	Lines   []string
}

// JobView is a copy of the job state for the UI.
type JobView struct {
	Name    string   `json:"name"`
	Running bool     `json:"running"`
	Error   string   `json:"error"`
	Lines   []string `json:"lines"`
}

// Snapshot copies the job state for JSON output.
func (j *Job) Snapshot() JobView {
	j.mu.Lock()
	defer j.mu.Unlock()
	lines := j.Lines
	if len(lines) > 12 {
		lines = lines[len(lines)-12:]
	}
	return JobView{Name: j.Name, Running: j.Running, Error: j.Error, Lines: append([]string(nil), lines...)}
}

// Start launches cmd in the background unless another job is running.
func (j *Job) Start(name string, cmds ...*exec.Cmd) error {
	j.mu.Lock()
	if j.Running {
		j.mu.Unlock()
		return fmt.Errorf("aguarde: %s em andamento", j.Name)
	}
	j.Name, j.Running, j.Error, j.Lines = name, true, "", nil
	j.mu.Unlock()

	go func() {
		var runErr error
		for _, cmd := range cmds {
			if runErr = j.run(cmd); runErr != nil {
				break
			}
		}
		j.mu.Lock()
		j.Running = false
		if runErr != nil {
			j.Error = runErr.Error()
		}
		j.mu.Unlock()
	}()
	return nil
}

func (j *Job) run(cmd *exec.Cmd) error {
	var buf bytes.Buffer
	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		pw.Close()
		pr.Close()
		return err
	}
	pw.Close()
	sc := bufio.NewScanner(pr)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		buf.WriteString(line + "\n")
		j.mu.Lock()
		j.Lines = append(j.Lines, line)
		if len(j.Lines) > 200 {
			j.Lines = j.Lines[len(j.Lines)-200:]
		}
		j.mu.Unlock()
	}
	pr.Close()
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(cmd.Path), err)
	}
	return nil
}
