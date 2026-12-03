package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

type manualDreamGate struct {
	entered chan struct{}
	exit    chan struct{}
}

func (*manualDreamGate) Model() string { return "manual-gate" }
func (g *manualDreamGate) Chat(ctx context.Context, _ llm.Request) (llm.Response, error) {
	select {
	case g.entered <- struct{}{}:
	default:
	}
	select {
	case <-ctx.Done():
		return llm.Response{}, ctx.Err()
	case <-g.exit:
		return llm.Response{Content: `{"memories":[],"threads":[],"reflections":[]}`}, nil
	}
}

func TestNativeDreamStatusUsesClockTimezoneAndPause(t *testing.T) {
	s := newTestService(t)
	if err := s.UpdateConfig(func(c *config.Config) {
		c.Person.Timezone = "America/New_York"
		c.Memory.DreamHour = 3
		c.Memory.DreamPaused = false
	}); err != nil {
		t.Fatal(err)
	}
	s.SetClock(FixedClock{T: time.Date(2026, 11, 29, 6, 0, 0, 0, time.UTC)})
	e := echo.New()
	NewHandler(s).Register(e)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodGet, "/littly/api/memory/dream/status", nil))
	var d struct {
		Next    time.Time `json:"nextRunAt"`
		Enabled bool      `json:"automaticEnabled"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	if !d.Enabled || !d.Next.Equal(time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("next=%v enabled=%v", d.Next, d.Enabled)
	}
	if err := s.UpdateConfig(func(c *config.Config) { c.Memory.DreamPaused = true }); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodGet, "/littly/api/memory/dream/status", nil))
	if strings.Contains(rec.Body.String(), `"automaticEnabled":true`) || !strings.Contains(rec.Body.String(), `"nextRunAt":""`) {
		t.Fatalf("paused next run fabricated: %s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodGet, "/littly/api/memory/staging", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"available":false`) {
		t.Fatalf("fake staging availability: %d %s", rec.Code, rec.Body.String())
	}
}

func TestManualDreamAdmissionRejectsMissingModelAndDuplicates(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)
	request := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, authenticatedTestRequest(http.MethodPost, "/littly/api/memory/staging/consolidate", nil))
		return rec
	}
	if rec := request(); rec.Code != 409 {
		t.Fatalf("missing model accepted: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := s.st.AppendMessage(t.Context(), store.Message{ID: "manual-source", PeopleID: OwnerID, ConversationID: "web:owner", Channel: "web", Role: "user", Content: "test fact", At: s.Now()}); err != nil {
		t.Fatal(err)
	}
	gate := &manualDreamGate{entered: make(chan struct{}, 1), exit: make(chan struct{})}
	s.SetLLM(gate)
	rec := request()
	if rec.Code != 202 || !strings.Contains(rec.Body.String(), `"status":"queued"`) {
		t.Fatalf("admission %d %s", rec.Code, rec.Body.String())
	}
	select {
	case <-gate.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("admitted job never started")
	}
	if rec := request(); rec.Code != 409 {
		t.Fatalf("duplicate job accepted: %d", rec.Code)
	}
	close(gate.exit)
	s.Stop() // waits for the owned worker; no detached goroutine survives Stop.
	s.mu.Lock()
	pending := s.manualDreamPending
	s.mu.Unlock()
	if pending {
		t.Fatal("manual admission claim leaked after worker completion")
	}
}
