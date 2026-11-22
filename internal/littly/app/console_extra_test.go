package app

import (
	"bytes"
	"encoding/json"
	"image/png"
	"mime/multipart"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func TestConsolePNGExportImportRoundTrip(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).RegisterConsole(e)
	req := httptest.NewRequest("GET", "/littly/api/console/characters/owner/export-png", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	if _, err := png.Decode(bytes.NewReader(rec.Body.Bytes())); err != nil {
		t.Fatal(err)
	}
	card, err := consolePNGCard(rec.Body.Bytes())
	if err != nil || card["name"] != s.Config().Person.Name {
		t.Fatal(card, err)
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "character.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(rec.Body.Bytes())
	_ = writer.Close()
	req = httptest.NewRequest("POST", "/littly/api/console/characters/import-png", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
}
func TestConsoleRelationsAndOwnerMemoryProfile(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).RegisterConsole(e)
	_ = s.st.Mutate(func(st *store.State) error {
		st.People = append(st.People, store.Person{ID: "friend", DisplayName: "Friend"})
		st.Memories = append(st.Memories, store.Memory{ID: "public", Visibility: "public", Title: "visible", Body: "yes"}, store.Memory{ID: "private", Visibility: "private", Title: "secret", Body: "NO"})
		return nil
	})
	code, _ := consoleTestRequest(t, e, "POST", "relations", `{"fromContactId":"owner","toContactId":"friend","type":"friend","description":"real relation"}`)
	if code != 200 {
		t.Fatal(code)
	}
	code, out := consoleTestRequest(t, e, "GET", "relations", "")
	if code != 200 || len(out["relations"].([]any)) != 1 {
		t.Fatal(out)
	}
	_, out = consoleTestRequest(t, e, "GET", "memory/profile", "")
	if out["entryCount"] != float64(1) {
		t.Fatal(out)
	}
}
func TestConsoleAutomaticGrowthDailyWindowAndNoAutoApply(t *testing.T) {
	s := newTestService(t)
	_ = s.st.Mutate(func(st *store.State) error {
		for _, id := range []string{"e1", "e2"} {
			st.Memories = append(st.Memories, store.Memory{ID: id, Visibility: "public", RecordTime: nowUTC()})
		}
		return nil
	})
	s.SetLLM(&fakeLLM{responses: []llm.Response{{Content: `{"summary":"growth","changes":[{"name":"curiosity","from":70,"to":71,"reason":"evidence","evidenceIds":["e1","e2"]}]}`}}})
	if err := s.RunConsoleGrowth(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.RunConsoleGrowth(t.Context()); err != nil {
		t.Fatal(err)
	}
	st := s.st.Snapshot()
	d, err := readConsole(&st)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Growth.Proposals) != 1 || s.Config().Person.Traits["curiosity"] != 70 {
		t.Fatal(d.Growth)
	}
	next, _ := d.Settings["growth.nextReviewAt"].(string)
	at, err := time.Parse(time.RFC3339Nano, next)
	if err != nil || at.Before(nowUTC()) {
		t.Fatal(next, err)
	}
}
func TestConsoleVoiceSecretsAndRuntimeRoundtrip(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).RegisterConsole(e)
	code, _ := consoleTestRequest(t, e, "PATCH", "bots/owner", `{"settings":{"voice":{"enabled":true,"model":"fish-test","apiKey":"fish-secret","deepgramApiKey":"dg-secret","referenceId":"voice-id","speed":1.2,"temperature":0.6}}}`)
	if code != 200 {
		t.Fatal(code)
	}
	_, out := consoleTestRequest(t, e, "GET", "bots/owner", "")
	b, _ := json.Marshal(out)
	if bytes.Contains(b, []byte("fish-secret")) || bytes.Contains(b, []byte("dg-secret")) {
		t.Fatal("credentials leaked")
	}
	st := s.st.Snapshot()
	raw, _ := json.Marshal(st.Meta["voice.runtime"])
	if !bytes.Contains(raw, []byte("fish-secret")) {
		t.Fatal("runtime config not persisted")
	}
}
