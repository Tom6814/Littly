package server

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// OwnerTokenStore persists the local owner bearer token inside the protected
// instance data directory. It exists so first-run local product mode can
// bootstrap controlled trace access without asking the user to understand an
// environment variable before they have a working product.
type OwnerTokenStore struct {
	mu   sync.Mutex
	path string
}

func NewOwnerTokenStore(dataDir string) *OwnerTokenStore {
	return &OwnerTokenStore{path: filepath.Join(dataDir, "owner_token")}
}

func (s *OwnerTokenStore) Load() (string, error) {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

func (s *OwnerTokenStore) Ensure() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if token, err := s.Load(); err == nil && token != "" {
		return token, nil
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate owner token: %w", err)
	}
	token := hex.EncodeToString(buf)
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return "", err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, []byte(token+"\n"), 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return "", err
	}
	return token, nil
}
