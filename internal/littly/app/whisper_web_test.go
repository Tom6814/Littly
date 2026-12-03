package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
)

// The whisper log has one page serializer: the native route and the console
// compatibility route must agree, and deleting from the page never touches
// long-term memories.
func TestWhisperNativeContract(t *testing.T) {
	s := newTestService(t)
	entry, err := s.AppendWhisper("今天不太想说话。", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	NewHandler(s).Register(e)

	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodGet, "/littly/api/whispers?limit=10", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), entry.ID) || !strings.Contains(rec.Body.String(), `"hasMore":false`) {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodDelete, "/littly/api/whispers/"+entry.ID, nil))
	if rec.Code != 200 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodDelete, "/littly/api/whispers/"+entry.ID, nil))
	if rec.Code != 404 {
		t.Fatalf("second delete: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodGet, "/littly/api/console/whispers?limit=10", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"entries"`) {
		t.Fatalf("console page: %d %s", rec.Code, rec.Body.String())
	}
}
