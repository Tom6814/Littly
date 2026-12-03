package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func TestDiaryNativeContract(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)
	day := s.LocalNow().Format("2006-01-02")
	if err := s.st.Mutate(func(st *store.State) error {
		st.Diaries = append(st.Diaries, store.Diary{ID: "d1", Day: day, Content: "今天写了心跳。", Mood: "平静", At: time.Now().UTC()})
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodGet, "/littly/api/diaries", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"date":"`+day+`"`) || !strings.Contains(rec.Body.String(), `"botId":"owner"`) {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodGet, "/littly/api/diaries/d1", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "今天写了心跳") {
		t.Fatalf("get: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodGet, "/littly/api/diaries/missing", nil))
	if rec.Code != 404 {
		t.Fatalf("missing diary: %d", rec.Code)
	}

	// Without a model the write path refuses instead of pretending.
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodPost, "/littly/api/diaries/write", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("write without model: %d %s", rec.Code, rec.Body.String())
	}

	// With a model, today's entry already exists: no second diary is invented.
	s.SetLLM(&scriptedLLM{})
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodPost, "/littly/api/diaries/write", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"alreadyWritten":true`) {
		t.Fatalf("already written: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodDelete, "/littly/api/diaries/d1", nil))
	if rec.Code != 200 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	if len(s.st.Snapshot().Diaries) != 0 {
		t.Fatal("diary not deleted")
	}
}
