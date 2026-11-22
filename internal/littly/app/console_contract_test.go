package app

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func consoleTestRequest(t *testing.T, e *echo.Echo, method, path, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, "/littly/api/console/"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer test-admin-token")
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	out := map[string]any{}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v (%s)", path, err, rec.Body.String())
	}
	if data, ok := out["data"].(map[string]any); ok {
		return rec.Code, data
	}
	return rec.Code, out
}
func TestConsoleUnknownFailsAndWritesPersist(t *testing.T) {
	t.Setenv("LITTLY_ADMIN_TOKEN", "test-admin-token")
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).RegisterConsole(e)
	code, _ := consoleTestRequest(t, e, "POST", "does-not-exist", `{"command":"send"}`)
	if code != 501 {
		t.Fatalf("unsupported mail operation = %d", code)
	}
	code, out := consoleTestRequest(t, e, "POST", "world-entries", `{"keys":["rain"],"content":"Bring an umbrella","constant":false,"probability":100}`)
	if code != 200 {
		t.Fatalf("create = %d %#v", code, out)
	}
	entry := out["entry"].(map[string]any)
	id := entry["id"].(string)
	code, out = consoleTestRequest(t, e, "POST", "world-entries/test", `{"text":"RAIN today"}`)
	if code != 200 || len(out["matchedIds"].([]any)) != 1 {
		t.Fatalf("match %#v", out)
	}
	if got := s.ConsoleWorldContext("rain"); !strings.Contains(got, "umbrella") {
		t.Fatalf("prompt context %q", got)
	}
	code, _ = consoleTestRequest(t, e, "PATCH", "world-entries/"+id, `{"enabled":false}`)
	if code != 200 {
		t.Fatal(code)
	}
	if s.ConsoleWorldContext("rain") != "" {
		t.Fatal("disabled entry still active")
	}
	code, _ = consoleTestRequest(t, e, "PATCH", "characters/owner", `{"name":"New name","card":{"description":"Biography","personality":"Self only","scenario":"Style","first_mes":"Hello"}}`)
	if code != 200 {
		t.Fatal(code)
	}
	code, out = consoleTestRequest(t, e, "GET", "characters", "")
	card := out["characters"].([]any)[0].(map[string]any)["card"].(map[string]any)
	if card["description"] != "Biography" || card["first_mes"] != "Hello" || card["personality"] != "Self only" {
		t.Fatalf("card roundtrip %#v", card)
	}
}
func TestConsoleMessageCursorDeleteRestoreAndIsolation(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).RegisterConsole(e)
	at := nowUTC()
	for _, m := range []store.Message{
		{ID: "a", PeopleID: "owner", At: at, Content: "one", Role: "user"},
		{ID: "b", PeopleID: "owner", At: at, Content: "two", Role: "assistant"},
		{ID: "c", PeopleID: "contact", At: at, Content: "private", Role: "user"},
	} {
		if _, err := s.st.AppendMessage(t.Context(), m); err != nil {
			t.Fatal(err)
		}
	}
	_, out := consoleTestRequest(t, e, "GET", "messages?sender=owner&limit=1", "")
	if !out["hasMore"].(bool) || out["messages"].([]any)[0].(map[string]any)["id"] != "b" {
		t.Fatal(out)
	}
	_, out = consoleTestRequest(t, e, "GET", "messages?sender=owner&before="+at.Format(time.RFC3339Nano)+"&beforeId=b", "")
	if len(out["messages"].([]any)) != 1 {
		t.Fatal(out)
	}
	code, _ := consoleTestRequest(t, e, "DELETE", "messages/a", "")
	if code != 200 {
		t.Fatal(code)
	}
	_, out = consoleTestRequest(t, e, "GET", "messages?sender=owner", "")
	if len(out["messages"].([]any)) != 1 {
		t.Fatal(out)
	}
	code, _ = consoleTestRequest(t, e, "POST", "messages/a/restore", `{}`)
	if code != 200 {
		t.Fatal(code)
	}
	_, out = consoleTestRequest(t, e, "GET", "messages?sender=owner", "")
	if len(out["messages"].([]any)) != 2 {
		t.Fatal(out)
	}
	code, _ = consoleTestRequest(t, e, "POST", "chat", `{"text":"hello","sender":"contact"}`)
	if code != 403 {
		t.Fatal(code)
	}
}
func TestConsoleScheduleClaimsAndRecordsGenerationFailure(t *testing.T) {
	s := newTestService(t)
	h := NewHandler(s)
	e := echo.New()
	h.RegisterConsole(e)
	code, out := consoleTestRequest(t, e, "POST", "scheduled-messages", `{"fireAt":"`+nowUTC().Add(time.Hour).Format(time.RFC3339Nano)+`","prompt":"say hello"}`)
	if code != 200 {
		t.Fatalf("create %d %#v", code, out)
	}
	if err := h.mutateConsole(func(d *consoleState, _ *store.State) error {
		d.Schedules[0].FireAt = nowUTC().Add(-time.Second)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RunConsoleSchedules(t.Context()); err != nil {
		t.Fatal(err)
	}
	st := s.st.Snapshot()
	d, _ := readConsole(&st)
	if d.Schedules[0].Status != "failed" || len(s.allArchiveMessages()) != 0 {
		t.Fatal(d.Schedules, s.allArchiveMessages())
	}
	if err := s.RunConsoleSchedules(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(s.allArchiveMessages()) != 0 {
		t.Fatal("failure retried as success")
	}
}
