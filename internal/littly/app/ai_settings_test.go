package app

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/labstack/echo/v4"
)

// newConsoleEcho wires the console routes for settings tests.
func newConsoleEcho(s *Service) *echo.Echo {
	e := echo.New()
	NewHandler(s).RegisterConsole(e)
	return e
}

// aiSettings is the shape the settings page reads back.
type aiSettings struct {
	Format    string   `json:"format"`
	Formats   []string `json:"formats"`
	BaseURL   string   `json:"baseURL"`
	ChatModel string   `json:"chatModel"`
	APIKeySet bool     `json:"apiKeySet"`
}

// TestAISettingsAcceptsEveryProtocol
// The operator can switch the wire protocol from settings, and the value read
// back is the normalized one.
func TestAISettingsAcceptsEveryProtocol(t *testing.T) {
	s := newTestService(t)
	e := newConsoleEcho(s)
	for _, format := range llm.SupportedProviderFormats() {
		_, out := consoleTestRequest(t, e, http.MethodPut, "settings/ai",
			`{"format":"`+format+`","apiKey":"key-`+format+`","chatModel":"m-`+format+`"}`)
		if out["error"] != nil {
			t.Fatalf("%s rejected: %v", format, out)
		}
		_, got := consoleTestRequest(t, e, http.MethodGet, "settings/ai", "")
		if got["format"] != format {
			t.Fatalf("stored format %v, want %s", got["format"], format)
		}
		if cfg := s.Config().Brain.Format; cfg != format {
			t.Fatalf("config format %q", cfg)
		}
	}
	// The list is served so the UI does not hard-code it.
	_, out := consoleTestRequest(t, e, http.MethodGet, "settings/ai", "")
	list, _ := out["formats"].([]any)
	if len(list) != len(llm.SupportedProviderFormats()) {
		t.Fatalf("formats list %v", out["formats"])
	}
}

// TestAISettingsRejectsUnknownProtocol
// An unsupported format is refused at save time rather than surfacing later as a
// confusing request-shape error.
func TestAISettingsRejectsUnknownProtocol(t *testing.T) {
	s := newTestService(t)
	e := newConsoleEcho(s)
	before := s.Config().Brain.Format
	code, _ := consoleTestRequest(t, e, http.MethodPut, "settings/ai", `{"format":"curl","apiKey":"k"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("status %d", code)
	}
	if s.Config().Brain.Format != before {
		t.Fatal("a rejected format was stored")
	}
}

// TestAISettingsFormatAliasAndDefaultEndpoint
// A friendly alias is normalized, and choosing a protocol without a base URL
// fills that protocol's default so the connection is usable immediately.
func TestAISettingsFormatAliasAndDefaultEndpoint(t *testing.T) {
	s := newTestService(t)
	e := newConsoleEcho(s)
	_, out := consoleTestRequest(t, e, http.MethodPut, "settings/ai", `{"format":"claude","apiKey":"k","baseURL":""}`)
	if out["error"] != nil {
		t.Fatalf("alias rejected: %v", out)
	}
	if got := s.Config().Brain.Format; got != llm.FormatAnthropic {
		t.Fatalf("format %q", got)
	}
	if got := s.Config().Brain.BaseURL; got != llm.DefaultBaseURL(llm.FormatAnthropic) {
		t.Fatalf("base url %q, want the anthropic default", got)
	}
}

// TestAISettingsNeverReturnsTheKey
// The key is write-only: settings report whether one is set, never the value.
func TestAISettingsNeverReturnsTheKey(t *testing.T) {
	s := newTestService(t)
	e := newConsoleEcho(s)
	consoleTestRequest(t, e, http.MethodPut, "settings/ai", `{"format":"openai","apiKey":"super-secret","chatModel":"m"}`)
	_, out := consoleTestRequest(t, e, http.MethodGet, "settings/ai", "")
	if out["apiKeySet"] != true {
		t.Fatalf("apiKeySet %v", out["apiKeySet"])
	}
	encoded, _ := json.Marshal(out)
	if contains([]string{`"super-secret"`}, string(encoded)) {
		t.Fatal("settings returned the API key")
	}
}

// TestFormatChangeFollowsTheDefaultEndpoint
// Switching protocol moves an untouched default endpoint with it, so choosing
// "google" is enough to get a usable connection. An endpoint the operator typed
// is never silently replaced.
func TestFormatChangeFollowsTheDefaultEndpoint(t *testing.T) {
	s := newTestService(t)
	e := newConsoleEcho(s)
	// Start from the shipped default (openai endpoint) and switch protocol.
	consoleTestRequest(t, e, http.MethodPut, "settings/ai", `{"format":"openai","apiKey":"k","baseURL":"https://api.deepseek.com"}`)
	consoleTestRequest(t, e, http.MethodPut, "settings/ai", `{"format":"google"}`)
	if got := s.Config().Brain.BaseURL; got != llm.DefaultBaseURL(llm.FormatGoogle) {
		t.Fatalf("untouched endpoint did not follow the format: %q", got)
	}
	// A hand-typed endpoint is preserved even when the format changes.
	consoleTestRequest(t, e, http.MethodPut, "settings/ai", `{"format":"anthropic","baseURL":"https://my-proxy.example/v1"}`)
	consoleTestRequest(t, e, http.MethodPut, "settings/ai", `{"format":"openai"}`)
	if got := s.Config().Brain.BaseURL; got != "https://my-proxy.example/v1" {
		t.Fatalf("operator endpoint replaced: %q", got)
	}
}

// TestEmbeddingAcceptsBothFormats
// The embedding connection is separate from the chat one, and its protocol
// decides which client is used: an OpenAI-shaped request to Gemini fails.
func TestEmbeddingAcceptsBothFormats(t *testing.T) {
	s := newTestService(t)
	e := newConsoleEcho(s)
	for _, tc := range []struct{ format, wantProvider, wantBase string }{
		{"openai", "openai", "https://api.openai.com/v1"},
		{"google", "google-generative-ai", "https://generativelanguage.googleapis.com"},
		{"gemini", "google-generative-ai", "https://generativelanguage.googleapis.com"},
	} {
		_, out := consoleTestRequest(t, e, http.MethodPut, "settings/ai",
			`{"embeddingConfig":{"format":"`+tc.format+`","model":"m","apiKeyEnv":"EMB_KEY"}}`)
		if out["error"] != nil {
			t.Fatalf("%s rejected: %v", tc.format, out)
		}
		cfg := s.Config().Memory
		if cfg.EmbeddingProvider != tc.wantProvider {
			t.Fatalf("%s -> provider %q", tc.format, cfg.EmbeddingProvider)
		}
		if cfg.EmbeddingBaseURL != tc.wantBase {
			t.Fatalf("%s -> base %q", tc.format, cfg.EmbeddingBaseURL)
		}
		if cfg.EmbeddingModel != "m" {
			t.Fatalf("%s -> model %q", tc.format, cfg.EmbeddingModel)
		}
	}
	if code, _ := consoleTestRequest(t, e, http.MethodPut, "settings/ai",
		`{"embeddingConfig":{"format":"curl"}}`); code != http.StatusBadRequest {
		t.Fatalf("unknown embedding format status %d", code)
	}
}

// TestEmbeddingIsReadBackInTheUiVocabulary
func TestEmbeddingIsReadBackInTheUiVocabulary(t *testing.T) {
	s := newTestService(t)
	e := newConsoleEcho(s)
	consoleTestRequest(t, e, http.MethodPut, "settings/ai",
		`{"embeddingConfig":{"format":"google","model":"text-embedding-004","apiKeyEnv":"E"}}`)
	_, out := consoleTestRequest(t, e, http.MethodGet, "settings/ai", "")
	ec, ok := out["embeddingConfig"].(map[string]any)
	if !ok {
		t.Fatalf("embeddingConfig missing: %v", out["embeddingConfig"])
	}
	if ec["format"] != "google" || ec["model"] != "text-embedding-004" {
		t.Fatalf("read back %+v", ec)
	}
	if out["embedding"] != true {
		t.Fatalf("embedding flag %v", out["embedding"])
	}
}

// TestAddressPastedAsApiKeyIsRejected
// The endpoint and the key sit next to each other in the form. Pasting the
// address into the key field produces a 401 from the provider that says nothing
// about the cause, so it has to be caught when it is still visible.
func TestAddressPastedAsApiKeyIsRejected(t *testing.T) {
	s := newTestService(t)
	e := newConsoleEcho(s)
	for _, bad := range []string{
		"https://newapi.example.com/v1",
		"http://127.0.0.1:3000/v1",
		"newapi.example.com/v1",
		"api.example.ai/v1",
	} {
		code, out := consoleTestRequest(t, e, http.MethodPut, "settings/ai",
			`{"apiKey":`+strconvQuote(bad)+`}`)
		if code != http.StatusBadRequest {
			t.Fatalf("%q accepted as a key (%d)", bad, code)
		}
		if detail, _ := out["detail"].(string); detail == "" {
			t.Fatalf("%q rejected without an explanation", bad)
		}
	}
	// A real-looking key is still accepted.
	if code, _ := consoleTestRequest(t, e, http.MethodPut, "settings/ai", `{"apiKey":"sk-abc123"}`); code != http.StatusOK {
		t.Fatalf("a real key was rejected: %d", code)
	}
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
