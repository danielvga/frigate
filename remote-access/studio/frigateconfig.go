package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
	"gopkg.in/yaml.v3"
)

var cameraNameRe = regexp.MustCompile(`^[a-z0-9_]{1,40}$`)

// CameraName turns "Câmera Entrada 1" into "camera_entrada_1".
func CameraName(label string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(strings.TrimSpace(label))) {
		switch {
		case unicode.Is(unicode.Mn, r):
			// drop accents
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			if s := b.String(); s != "" && !strings.HasSuffix(s, "_") {
				b.WriteByte('_')
			}
		}
	}
	name := strings.Trim(b.String(), "_")
	if len(name) > 40 {
		name = name[:40]
	}
	return name
}

// NewCamera is what the UI sends to add a camera.
type NewCamera struct {
	Label     string `json:"label"`
	RecordURI string `json:"record_uri"`
	DetectURI string `json:"detect_uri"`
}

func mappingValue(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func ensureMapping(m *yaml.Node, key string) *yaml.Node {
	if v := mappingValue(m, key); v != nil {
		if v.Kind != yaml.MappingNode {
			*v = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		}
		return v
	}
	k := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}
	v := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	m.Content = append(m.Content, k, v)
	return v
}

func removeKey(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}

func setKey(m *yaml.Node, key string, value any) error {
	var v yaml.Node
	if err := v.Encode(value); err != nil {
		return err
	}
	removeKey(m, key)
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, &v)
	return nil
}

func loadConfig(path string) (*yaml.Node, *yaml.Node, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, nil, fmt.Errorf("config.yml inválido: %w", err)
	}
	if doc.Kind == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, nil, errors.New("config.yml inválido")
	}
	return &doc, doc.Content[0], nil
}

func saveConfig(path string, doc *yaml.Node) error {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return err
	}
	_ = enc.Close()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ListCameras returns the camera names in config.yml.
func ListCameras(path string) ([]string, error) {
	_, root, err := loadConfig(path)
	if err != nil {
		return nil, err
	}
	cams := mappingValue(root, "cameras")
	var names []string
	if cams != nil && cams.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(cams.Content); i += 2 {
			if enabled := mappingValue(cams.Content[i+1], "enabled"); enabled != nil && enabled.Value == "false" {
				continue
			}
			names = append(names, cams.Content[i].Value)
		}
	}
	return names, nil
}

// AddCamera writes a camera into config.yml using go2rtc restreams, which
// is what Frigate recommends: one connection to the camera, smooth live view.
func AddCamera(path string, c NewCamera) (string, error) {
	name := CameraName(c.Label)
	if !cameraNameRe.MatchString(name) {
		return "", errors.New("nome da câmera inválido")
	}
	if !strings.HasPrefix(c.RecordURI, "rtsp://") && !strings.HasPrefix(c.RecordURI, "rtsps://") {
		return "", errors.New("endereço de vídeo inválido (precisa começar com rtsp://)")
	}
	if c.DetectURI == "" {
		c.DetectURI = c.RecordURI
	}

	doc, root, err := loadConfig(path)
	if err != nil {
		return "", err
	}
	cams := ensureMapping(root, "cameras")
	if mappingValue(cams, name) != nil {
		return "", fmt.Errorf("já existe uma câmera chamada %s", name)
	}
	// The kit ships a disabled placeholder; drop it once a real camera exists.
	if ex := mappingValue(cams, "exemplo"); ex != nil {
		if en := mappingValue(ex, "enabled"); en != nil && en.Value == "false" {
			removeKey(cams, "exemplo")
		}
	}

	streams := ensureMapping(ensureMapping(root, "go2rtc"), "streams")
	if err := setKey(streams, name, []string{c.RecordURI}); err != nil {
		return "", err
	}
	inputs := []map[string]any{}
	if c.DetectURI != c.RecordURI {
		if err := setKey(streams, name+"_sub", []string{c.DetectURI}); err != nil {
			return "", err
		}
		inputs = append(inputs,
			map[string]any{"path": "rtsp://127.0.0.1:8554/" + name, "input_args": "preset-rtsp-restream", "roles": []string{"record"}},
			map[string]any{"path": "rtsp://127.0.0.1:8554/" + name + "_sub", "input_args": "preset-rtsp-restream", "roles": []string{"detect"}},
		)
	} else {
		inputs = append(inputs,
			map[string]any{"path": "rtsp://127.0.0.1:8554/" + name, "input_args": "preset-rtsp-restream", "roles": []string{"detect", "record"}},
		)
	}
	camera := map[string]any{
		"enabled": true,
		"ffmpeg":  map[string]any{"inputs": inputs},
	}
	if err := setKey(cams, name, camera); err != nil {
		return "", err
	}
	return name, saveConfig(path, doc)
}

// RemoveCamera deletes a camera and its go2rtc streams.
func RemoveCamera(path, name string) error {
	doc, root, err := loadConfig(path)
	if err != nil {
		return err
	}
	if cams := mappingValue(root, "cameras"); cams != nil {
		removeKey(cams, name)
	}
	if g := mappingValue(root, "go2rtc"); g != nil {
		if s := mappingValue(g, "streams"); s != nil {
			removeKey(s, name)
			removeKey(s, name+"_sub")
		}
	}
	return saveConfig(path, doc)
}
