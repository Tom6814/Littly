package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/labstack/echo/v4"
)

// TestAISettingsOverRealHTTP exercises the settings endpoints the way the UI
// calls them: through the registered routes on a live server, not by calling the
// handler directly.
func TestAISettingsOverRealHTTP(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)
	srv := httptest.NewServer(e)
	defer srv.Close()

	put := func(body string) int {
		req, err := http.NewRequest(http.MethodPut, srv.URL+"/littly/api/console/settings/ai", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer test-admin-token")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode
	}

	for _, format := range llm.SupportedProviderFormats() {
		if code := put(`{"format":"` + format + `","apiKey":"k-` + format + `","chatModel":"m"}`); code != http.StatusOK {
			t.Fatalf("%s: status %d", format, code)
		}
		// The stored configuration is what the client factory will read.
		if got := s.Config().Brain.Format; got != format {
			t.Fatalf("config format %q after saving %q", got, format)
		}
		// And the factory builds a client for it.
		cfg := s.Config().Brain
		cfg.APIKey = "k-" + format
		if _, err := llm.New(cfg); err != nil {
			t.Fatalf("%s: client not buildable: %v", format, err)
		}
	}
	if code := put(`{"format":"not-a-protocol"}`); code != http.StatusBadRequest {
		t.Fatalf("unknown protocol status %d", code)
	}
}

// TestVisionIsAFlagOnTheModel
// Vision is not a second connection any more: it says whether the model reads
// images, and nothing else. Turning it on must not introduce a second endpoint
// that the chat model does not use.
func TestVisionIsAFlagOnTheModel(t *testing.T) {
	s := newTestService(t)
	e := newConsoleEcho(s)
	if _, out := consoleTestRequest(t, e, http.MethodPut, "settings/vision", `{"vision":true}`); out["error"] != nil {
		t.Fatalf("vision flag rejected: %v", out)
	}
	if !s.Config().Brain.Vision {
		t.Fatal("flag not stored")
	}
	_, out := consoleTestRequest(t, e, http.MethodGet, "settings/vision", "")
	if out["enabled"] != true && out["vision"] != true {
		t.Fatalf("read back %v", out)
	}
	if _, hasFormat := out["format"]; !hasFormat {
		t.Fatal("the connection it uses should still be reported")
	}
	// Off again.
	consoleTestRequest(t, e, http.MethodPut, "settings/vision", `{"vision":false}`)
	if s.Config().Brain.Vision {
		t.Fatal("flag not cleared")
	}
}
