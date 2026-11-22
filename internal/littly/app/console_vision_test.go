package app

import (
	"encoding/base64"
	"encoding/json"
	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/llm"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func TestPhotoAnalysisUsesRealMultimodalRequestAndPersists(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	h := NewHandler(s)
	h.RegisterConsole(e)
	const imageData = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jR1EAAAAASUVORK5CYII="
	bytes, _ := base64.StdEncoding.DecodeString(imageData)
	dir := filepath.Join(s.dataDir, "console-photos")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tiny.png"), bytes, 0600); err != nil {
		t.Fatal(err)
	}
	if err := h.mutateConsole(func(d *consoleState, _ *store.State) error {
		d.Photos = []consolePhoto{{ID: "tiny", BotID: "owner", File: "tiny.png", Mime: "image/png", SemanticStatus: "none"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer vision-secret" {
			t.Errorf("provider request %s auth invalid", r.URL.Path)
			http.Error(w, "bad", 400)
			return
		}
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Content any `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.Model != "vision-fixture" || len(body.Messages) != 2 {
			t.Error("wrong model payload")
		}
		parts, ok := body.Messages[1].Content.([]any)
		if !ok || len(parts) != 2 {
			t.Error("image not delivered")
		}
		raw, _ := json.Marshal(parts)
		if !strings.Contains(string(raw), "data:image/png;base64,"+imageData) {
			t.Error("image bytes changed")
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": `{"caption":"一张浅色图片","tags":["浅色"],"category":"illustration","meme":""}`}}}})
	}))
	defer provider.Close()
	// The model config carries both the capability flag and the connection now.
	_ = s.UpdateConfig(func(cfg *config.Config) {
		cfg.Brain.Vision = true
		cfg.Brain.BaseURL = provider.URL
		cfg.Brain.Model = "vision-fixture"
		cfg.Brain.APIKey = "vision-secret"
	})
	status, _ := consoleTestRequest(t, e, "PUT", "settings/vision", `{"vision":true}`)
	if status != 200 {
		t.Fatal(status)
	}
	status, view := consoleTestRequest(t, e, "GET", "settings/vision", "")
	b, _ := json.Marshal(view)
	if status != 200 || strings.Contains(string(b), "vision-secret") {
		t.Fatalf("secret exposed %d %s", status, b)
	}
	status, out := consoleTestRequest(t, e, "POST", "photos/analyze", `{"botId":"owner","ids":["tiny"]}`)
	if status != 200 || out["analyzed"] != float64(1) || calls.Load() != 1 {
		t.Fatalf("analysis %d %#v calls=%d", status, out, calls.Load())
	}
	st := s.st.Snapshot()
	d, err := readConsole(&st)
	if err != nil {
		t.Fatal(err)
	}
	photo := d.Photos[0]
	if photo.Caption != "一张浅色图片" || photo.SemanticStatus != "done" || len(photo.Tags) != 1 {
		t.Fatalf("not persisted %+v", photo)
	}
	status, out = consoleTestRequest(t, e, "POST", "photos/analyze", `{"botId":"owner","limit":5}`)
	if status != 200 || out["analyzed"] != float64(0) || calls.Load() != 1 {
		t.Fatal("batch did not skip completed")
	}
}
func TestPhotoAnalysisNoProviderAndFailureAreReal(t *testing.T) {
	s := newTestService(t)
	h := NewHandler(s)
	e := echo.New()
	h.RegisterConsole(e)
	if status, _ := consoleTestRequest(t, e, "POST", "photos/analyze", `{}`); status != 409 {
		t.Fatal(status)
	}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"choices":[{"message":{"content":"not json"}}]}`))
	}))
	defer provider.Close()
	dir := filepath.Join(s.dataDir, "console-photos")
	_ = os.MkdirAll(dir, 0700)
	_ = os.WriteFile(filepath.Join(dir, "image.png"), []byte("fixture"), 0600)
	_ = h.mutateConsole(func(d *consoleState, st *store.State) error {
		d.Photos = []consolePhoto{{ID: "bad", File: "image.png", Mime: "image/png"}}
		return nil
	})
	// The model must be declared able to read images, and pointed at the fake
	// provider, for the failure path to be the model's rather than the config's.
	_ = s.UpdateConfig(func(cfg *config.Config) {
		cfg.Brain.Vision = true
		cfg.Brain.BaseURL = provider.URL
		cfg.Brain.Model = "vision"
		cfg.Brain.APIKey = "secret"
	})
	code, out := consoleTestRequest(t, e, "POST", "photos/analyze", `{"ids":["bad"]}`)
	if code != 200 || out["failed"] != float64(1) || out["analyzed"] != float64(0) {
		t.Fatalf("fake success %d %#v", code, out)
	}
	st := s.st.Snapshot()
	d, _ := readConsole(&st)
	if d.Photos[0].SemanticStatus != "failed" || d.Photos[0].SemanticError == "" {
		t.Fatal("failure not recorded")
	}
}

// TestLegacyVisionConfigIsAdopted
// The caption connection used to be a second, separate connection. It now lives
// on the model; adopting it must keep the flag and the credential, and must not
// leave the old entry behind to be adopted again.
func TestLegacyVisionConfigIsAdopted(t *testing.T) {
	s := newTestService(t)
	if err := s.st.Mutate(func(st *store.State) error {
		st.Meta["vision.runtime"] = map[string]any{
			"enabled": true, "format": "gemini",
			"baseURL": "https://generativelanguage.googleapis.com",
			"model":   "gemini-2.0-flash", "apiKey": "gk",
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s.adoptLegacyVision()
	brain := s.Config().Brain
	// The chat model is not the model that was captioning, so nothing proves it
	// reads images. Claiming otherwise would make her answer a picture she
	// cannot see.
	if brain.Vision {
		t.Fatalf("vision claimed for a model that never read images: %+v", brain)
	}
	st0 := s.st.Snapshot()
	if note, _ := st0.Meta["vision.migration_note"].(string); note == "" {
		t.Fatal("no explanation left for the operator")
	}
	st := s.st.Snapshot()
	if _, ok := st.Meta["vision.runtime"]; ok {
		t.Fatal("legacy entry left behind; it would be adopted again")
	}
	_ = llm.FormatGoogle
}
