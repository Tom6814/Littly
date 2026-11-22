package app

import (
	"net/http"
	"testing"
)

// TestAIProvidersMapsMemohClientTypes
// The four protocols Littly speaks are exactly the ones Memoh records on a
// provider; anything else must be reported as unsupported rather than guessed.
func TestAIProvidersMapsMemohClientTypes(t *testing.T) {
	cases := map[string]string{
		"openai-completions":   "openai",
		"openai-responses":     "responses",
		"anthropic-messages":   "anthropic",
		"google-generative-ai": "google",
		// Provider kinds that are not chat protocols.
		"openai-speech":        "",
		"edge-speech":          "",
		"github-copilot":       "",
		"totally-unknown-type": "",
	}
	for clientType, want := range cases {
		if got := llmFormatForClientType(clientType); got != want {
			t.Fatalf("%s -> %q, want %q", clientType, got, want)
		}
	}
}

// TestAIProvidersReportMissingDatabase
// Without the Memoh database there is nothing to list. Returning an empty list as
// if the operator had configured nothing would be a lie; the response says why.
func TestAIProvidersReportMissingDatabase(t *testing.T) {
	s := newTestService(t)
	e := newConsoleEcho(s)
	code, out := consoleTestRequest(t, e, http.MethodGet, "ai/providers", "")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if out["available"] != false {
		t.Fatalf("available %v", out["available"])
	}
	note, _ := out["note"].(string)
	if note == "" {
		t.Fatal("no explanation for the empty list")
	}
	formats, _ := out["formats"].([]any)
	if len(formats) != 4 {
		t.Fatalf("formats %v", out["formats"])
	}
	providers, _ := out["providers"].([]any)
	if len(providers) != 0 {
		t.Fatalf("providers %v", providers)
	}
}

// TestProviderFormatMapsToMemohClientType
// Creating a provider must store the name Memoh uses, or the two sides disagree
// about what protocol the record is.
func TestProviderFormatMapsToMemohClientType(t *testing.T) {
	cases := map[string]string{
		"openai":    "openai-completions",
		"responses": "openai-responses",
		"anthropic": "anthropic-messages",
		"google":    "google-generative-ai",
	}
	for format, want := range cases {
		got, err := clientTypeForFormat(format)
		if err != nil || got != want {
			t.Fatalf("%s -> %q (%v), want %q", format, got, err, want)
		}
	}
	if _, err := clientTypeForFormat("curl"); err == nil {
		t.Fatal("unknown format accepted")
	}
}

// TestProviderWritesRefuseWithoutTheDatabase
// The write path stores into Memoh's table. Without it there is nowhere to write,
// and saying so is better than pretending the provider was saved.
func TestProviderWritesRefuseWithoutTheDatabase(t *testing.T) {
	s := newTestService(t)
	e := newConsoleEcho(s)
	code, out := consoleTestRequest(t, e, http.MethodPost, "ai/providers",
		`{"name":"x","format":"openai","baseURL":"https://example.com"}`)
	if code != http.StatusServiceUnavailable {
		t.Fatalf("status %d", code)
	}
	if out["error"] != "providers_unavailable" {
		t.Fatalf("error %v", out["error"])
	}
}
