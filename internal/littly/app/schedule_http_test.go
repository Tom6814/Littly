package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/labstack/echo/v4"
)

func TestScheduleNativeCancelPreventsGenerationAndPreservesHistory(t *testing.T) {
	s := newTestService(t)
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	s.SetClock(FixedClock{T: now})
	model := &recordingLLM{responses: []llm.Response{{Content: "must-not-send"}}}
	s.SetLLM(model)
	e := echo.New()
	NewHandler(s).Register(e)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, authenticatedTestRequest(method, path, strings.NewReader(body)))
		return rec
	}
	created := call(http.MethodPost, "/littly/api/scheduled-messages", `{"fireAt":"2026-11-30T10:01:00Z","prompt":"test promise","strictness":3}`)
	if created.Code != 200 {
		t.Fatalf("create %d %s", created.Code, created.Body.String())
	}
	var receipt struct {
		ScheduledMessage consoleSchedule `json:"scheduledMessage"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &receipt); err != nil {
		t.Fatal(err)
	}
	id := receipt.ScheduledMessage.ID
	cancelled := call(http.MethodDelete, "/littly/api/scheduled-messages/"+id, "")
	if cancelled.Code != 200 {
		t.Fatalf("cancel %d %s", cancelled.Code, cancelled.Body.String())
	}
	s.SetClock(FixedClock{T: now.Add(2 * time.Minute)})
	if err := s.RunConsoleSchedules(t.Context()); err != nil {
		t.Fatal(err)
	}
	model.mu.Lock()
	calls := len(model.requests)
	model.mu.Unlock()
	if calls != 0 {
		t.Fatalf("cancelled schedule triggered %d model calls", calls)
	}
	list := call(http.MethodGet, "/littly/api/scheduled-messages", "")
	if list.Code != 200 || !strings.Contains(list.Body.String(), `"status":"cancelled"`) {
		t.Fatalf("cancelled history lost: %d %s", list.Code, list.Body.String())
	}
	legacy := call(http.MethodGet, "/littly/api/console/scheduled-messages", "")
	if legacy.Code != 200 || !strings.Contains(legacy.Body.String(), id) {
		t.Fatal("compatibility list did not retain cancellation")
	}
	patch := call(http.MethodPatch, "/littly/api/scheduled-messages/"+id, `{"status":"pending"}`)
	if patch.Code != 400 {
		t.Fatalf("past cancelled schedule reactivated: %d", patch.Code)
	}
}

func TestScheduleNativeUpdateRejectsInvalidToleranceAndForeignIdentity(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, authenticatedTestRequest(method, path, strings.NewReader(body)))
		return rec
	}
	future := s.Now().Add(time.Hour).Format(time.RFC3339Nano)
	body := `{"fireAt":"` + future + `","prompt":"test","strictness":3}`
	rec := call(http.MethodPost, "/littly/api/scheduled-messages", body)
	var out struct {
		ScheduledMessage consoleSchedule `json:"scheduledMessage"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	rec = call(http.MethodPatch, "/littly/api/scheduled-messages/"+out.ScheduledMessage.ID, `{"tolerance":-1}`)
	if rec.Code != 400 {
		t.Fatalf("negative tolerance update accepted: %d", rec.Code)
	}
	rec = call(http.MethodPost, "/littly/api/scheduled-messages", `{"botId":"other","fireAt":"`+future+`","prompt":"test"}`)
	if rec.Code != 403 {
		t.Fatalf("foreign identity accepted: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/littly/api/scheduled-messages", nil))
	if rec.Code != 401 {
		t.Fatalf("unauthed schedule list=%d", rec.Code)
	}
}
