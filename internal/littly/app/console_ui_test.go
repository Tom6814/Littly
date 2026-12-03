package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/felinics/memoh/internal/littly/store"

	"github.com/labstack/echo/v4"
)

func TestHandlerServesTheConsoleFromDist(t *testing.T) {
	dist := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dist, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte(`<div id="console-marker"></div>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "assets", "app.js"), []byte(`console.log("app")`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LITTLY_UI_DIST", dist)

	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)

	do := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
	if rec := do("/littly/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "console-marker") {
		t.Fatalf("index: %d %q", rec.Code, rec.Body.String())
	}
	// A client route (history mode) reloads to the same shell.
	if rec := do("/littly/today"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "console-marker") {
		t.Fatalf("deep link: %d %q", rec.Code, rec.Body.String())
	}
	if rec := do("/littly/assets/app.js"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "app") {
		t.Fatalf("asset: %d %q", rec.Code, rec.Body.String())
	}
	if rec := do("/littly/assets/missing.js"); rec.Code != 404 {
		t.Fatalf("missing asset: %d", rec.Code)
	}
	// The API keeps its own auth even though the shell is public.
	if rec := do("/littly/api/today"); rec.Code != 401 {
		t.Fatalf("api without auth: %d", rec.Code)
	}
}

func TestReadyReportsDegradedCapabilities(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)

	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/littly/api/ready", nil))
	if rec.Code != 200 {
		t.Fatalf("ready: %d %s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["ready"] != true {
		t.Fatalf("core not ready: %v", body)
	}
	degraded, _ := body["degraded"].([]any)
	hasModel := false
	for _, d := range degraded {
		if d == "model" {
			hasModel = true
		}
	}
	if !hasModel {
		t.Fatalf("missing model not reported as degraded: %v", body)
	}
	core, _ := body["core"].(map[string]any)
	build, _ := core["build"].(map[string]any)
	if build["stamp"] != BuildStamp() {
		t.Fatalf("build stamp=%v, want %q", build["stamp"], BuildStamp())
	}
	if core["state_schema"] != float64(store.SchemaVersion) {
		t.Fatalf("state schema=%v, want %d", core["state_schema"], store.SchemaVersion)
	}
}

// Opening the data records which build produced it.
func TestNewRecordsBuildProvenance(t *testing.T) {
	s := newTestService(t)
	stamp, _ := s.st.Snapshot().Meta["littly.built_by"].(string)
	if stamp != BuildStamp() {
		t.Fatalf("built_by=%q, want %q", stamp, BuildStamp())
	}
}

// A capability that does not exist yet must say so instead of returning an
// empty list that looks like "nothing installed".
func TestPluginsEndpointRefusesInsteadOfPretending(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)

	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodGet, "/littly/api/console/plugins", nil))
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("plugins: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "plugins.unavailable") {
		t.Fatalf("plugins body: %s", rec.Body.String())
	}
}
