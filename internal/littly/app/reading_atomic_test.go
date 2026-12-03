package app

import (
	"encoding/json"
	"github.com/felinics/memoh/internal/littly/config"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func readingService(t *testing.T) *Service {
	t.Helper()
	s := newTestService(t)
	if err := s.SetExtensionEnabled("reading", true); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestReadingConcurrentSaveDeduplicates(t *testing.T) {
	s := readingService(t)
	const callers = 16
	results := make(chan string, callers)
	errs := make(chan error, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := s.toolReadingSave("https://example.test/same", "title", "")
			results <- out
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	saved := 0
	for out := range results {
		var receipt struct {
			Saved bool `json:"saved"`
		}
		if err := json.Unmarshal([]byte(out), &receipt); err != nil {
			t.Fatal(err)
		}
		if receipt.Saved {
			saved++
		}
	}
	entries, err := s.readReadingList()
	if err != nil || len(entries) != 1 || saved != 1 {
		t.Fatalf("saved=%d entries=%d err=%v", saved, len(entries), err)
	}
}

func TestReadingProspectiveByteLimitPreservesExistingFile(t *testing.T) {
	s := readingService(t)
	p, err := s.readingPath()
	if err != nil {
		t.Fatal(err)
	}
	entry := readingEntry{URL: "https://example.test/existing", Note: strings.Repeat("x", readingMaxBytes-180)}
	data, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	if len(data) >= readingMaxBytes {
		t.Fatal("invalid boundary fixture")
	}
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.toolReadingSave("https://example.test/new", "title", strings.Repeat("z", 500)); err == nil {
		t.Fatal("save exceeded the resulting file size limit")
	}
	after, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(data) {
		t.Fatal("failed save changed the original file")
	}
}

func TestReadingRefusesCorruptAndOversizedFiles(t *testing.T) {
	for _, data := range []string{"{unfinished", strings.Repeat("x", readingMaxBytes+1)} {
		t.Run(stringSizeName(data), func(t *testing.T) {
			s := readingService(t)
			p, err := s.readingPath()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := s.toolReadingSave("https://example.test/new", "", ""); err == nil {
				t.Fatal("invalid existing list was overwritten")
			}
			after, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != data {
				t.Fatal("invalid original content was lost")
			}
		})
	}
}
func stringSizeName(s string) string {
	if len(s) > readingMaxBytes {
		return "oversized"
	}
	return "corrupt"
}

func TestReadingRejectsSymlinkOutsideWorkspace(t *testing.T) {
	s := readingService(t)
	outside := filepath.Join(t.TempDir(), "outside.jsonl")
	original := []byte("{\"url\":\"https://example.test/original\"}\n")
	if err := os.WriteFile(outside, original, 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := s.readingPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, p); err != nil {
		t.Fatal(err)
	}
	if _, err := s.toolReadingSave("https://example.test/new", "", ""); err == nil {
		t.Fatal("followed an external symlink")
	}
	after, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(original) {
		t.Fatal("external file changed")
	}
}

func TestReadingRejectsMalformedAndTruncatedURLs(t *testing.T) {
	s := readingService(t)
	for _, raw := range []string{"http://", "https://user:password@example.test/", "https://example.test/" + strings.Repeat("a", 2000)} {
		if _, err := s.toolReadingSave(raw, "", ""); err == nil {
			t.Errorf("accepted invalid URL %q", raw[:min(len(raw), 80)])
		}
	}
}

func TestReadingRespectsWorkbenchFileLimit(t *testing.T) {
	s := readingService(t)
	if err := s.UpdateConfig(func(c *config.Config) { c.Workbench.MaxFileBytes = 64 }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.toolReadingSave("https://example.test/new", "", strings.Repeat("z", 100)); err == nil {
		t.Fatal("extension bypassed the configured workspace file limit")
	}
}
