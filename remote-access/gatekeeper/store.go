package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sync"
	"time"
)

// clientIDPattern restricts client ids to values that are safe to use as a
// DNS label (they become <id>.<domain>).
var clientIDPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{1,30}[a-z0-9])?$`)

// Client is one subscriber site (one store running Frigate locally).
type Client struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	TokenSHA256 string `json:"token_sha256"`
	Active      bool   `json:"active"`
}

type clientsFile struct {
	Clients []Client `json:"clients"`
}

// Store holds the client list and reloads it from disk when the file
// changes, so subscriptions can be suspended without restarting anything.
type Store struct {
	path string

	mu      sync.RWMutex
	clients map[string]Client
	modTime time.Time
	size    int64
}

// NewStore loads the clients file and fails if it is missing or invalid.
func NewStore(path string) (*Store, error) {
	s := &Store{path: path}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return err
	}

	var parsed clientsFile
	if err := json.Unmarshal(data, &parsed); err != nil {
		return fmt.Errorf("parse %s: %w", s.path, err)
	}

	clients := make(map[string]Client, len(parsed.Clients))
	for _, c := range parsed.Clients {
		if !clientIDPattern.MatchString(c.ID) {
			return fmt.Errorf("invalid client id %q", c.ID)
		}
		if _, dup := clients[c.ID]; dup {
			return fmt.Errorf("duplicate client id %q", c.ID)
		}
		if len(c.TokenSHA256) != sha256.Size*2 {
			return fmt.Errorf("client %q: token_sha256 must be 64 hex chars", c.ID)
		}
		clients[c.ID] = c
	}

	info, err := os.Stat(s.path)
	if err != nil {
		return err
	}

	s.mu.Lock()
	s.clients = clients
	s.modTime = info.ModTime()
	s.size = info.Size()
	s.mu.Unlock()
	return nil
}

// Refresh reloads the file if it changed. A broken file keeps the last good
// list in memory and returns the error so it can be logged.
func (s *Store) Refresh() error {
	info, err := os.Stat(s.path)
	if err != nil {
		return err
	}
	s.mu.RLock()
	unchanged := info.ModTime().Equal(s.modTime) && info.Size() == s.size
	s.mu.RUnlock()
	if unchanged {
		return nil
	}
	return s.load()
}

// Get returns the client with the given id.
func (s *Store) Get(id string) (Client, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.clients[id]
	return c, ok
}

// Authenticate reports whether id exists, is active and token matches.
func (s *Store) Authenticate(id, token string) bool {
	c, ok := s.Get(id)
	if !ok || !c.Active || token == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(HashToken(token)), []byte(c.TokenSHA256)) == 1
}

// IsActive reports whether id exists and its subscription is active.
func (s *Store) IsActive(id string) bool {
	c, ok := s.Get(id)
	return ok && c.Active
}

// HashToken returns the hex SHA-256 of a client token.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
