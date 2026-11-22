package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/felinics/memoh/internal/littly/store"
)

type MemoryVersion struct {
	ID        string `json:"id"`
	Version   int    `json:"version"`
	At        string `json:"at"`
	Path      string `json:"path"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Status    string `json:"status"`
	Truncated bool   `json:"truncated,omitempty"`
}

// MemoryVersions returns archived revisions for one memory. The current file is
// not copied here; the caller already reads it from the index. Archive files are
// immutable and newest-first.
func (s *Service) MemoryVersions(id string) ([]MemoryVersion, error) {
	if strings.ContainsAny(id, "/\\") || id == "." || id == ".." {
		return nil, fmt.Errorf("invalid memory id")
	}
	dir, err := s.vault.safePath(filepath.Join("_history", "memories", id))
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return []MemoryVersion{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]MemoryVersion, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		title, body, status := memoryFileSummary(raw)
		out = append(out, MemoryVersion{ID: id, At: strings.TrimSuffix(e.Name(), ".md"), Path: p, Title: title, Body: body, Status: status})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At > out[j].At })
	for i := range out {
		out[i].Version = len(out) - i
	}
	if len(out) > 100 {
		out = out[:100]
	}
	return out, nil
}

func memoryFileSummary(raw []byte) (title, body, status string) {
	parts := strings.SplitN(string(raw), "---\n", 3)
	if len(parts) != 3 {
		return "", "", ""
	}
	var m store.Memory
	if err := jsonUnmarshal([]byte(parts[1]), &m); err != nil {
		return "", "", ""
	}
	body = strings.TrimSpace(parts[2])
	if len([]rune(body)) > 800 {
		body = string([]rune(body)[:800]) + "…"
	}
	return m.Title, body, m.Status
}

func jsonUnmarshal(raw []byte, out any) error {
	return json.Unmarshal(raw, out)
}
