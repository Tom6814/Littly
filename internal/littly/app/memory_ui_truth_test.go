package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func TestMemoryProfileSummaryDoesNotRepeatImportedTitlePrefix(t *testing.T) {
	s := newTestService(t)
	rows := []store.Memory{
		{ID: "import-prefix", Title: "他今天买花", Body: "他今天买花并记住了生日。", Domain: "life", Visibility: "public", PeopleIDs: []string{OwnerID}},
		{ID: "distinct-title", Title: "生日礼物", Body: "他今天买花并记住了生日。", Domain: "life", Visibility: "public", PeopleIDs: []string{OwnerID}},
	}
	for _, m := range rows {
		if _, err := s.addMemory(m); err != nil {
			t.Fatal(err)
		}
	}
	e := echo.New()
	NewHandler(s).Register(e)
	req := authenticatedTestRequest(http.MethodGet, "/littly/api/memory/profile?contactId=owner", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("summary=%d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "他今天买花：他今天买花") {
		t.Fatal("summary repeated title already present at start of the body")
	}
	if !strings.Contains(body, "生日礼物：他今天买花并记住了生日") {
		t.Fatal("distinct title was not retained")
	}
}

func TestSupersededHistoryIsVisibleButNeverReactivatedByRead(t *testing.T) {
	s := newTestService(t)
	item := store.Memory{ID: "merged-memory", Title: "Merged", Body: "archived but authorized", Domain: "feelings", Visibility: "relationship", VisibilityPeopleID: OwnerID, PeopleIDs: []string{OwnerID}, Status: "superseded"}
	if err := s.st.Mutate(func(st *store.State) error {
		if st.Meta == nil {
			st.Meta = map[string]any{}
		}
		st.Meta["console.memory_history"] = map[string]any{item.ID: map[string]any{"memory": item, "deletedAt": s.Now(), "reason": "migration_dedup:normalized_exact", "tags": []string{}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	NewHandler(s).Register(e)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodGet, "/littly/api/memory/entries?domain=history&contactId=owner", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), item.ID) {
		t.Fatalf("history hidden: %d %s", rec.Code, rec.Body.String())
	}
	if len(s.st.Snapshot().Memories) != 0 {
		t.Fatal("history read inserted or reactivated memory")
	}
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodGet, "/littly/api/memory/entries?domain=history&contactId=alice", nil))
	if rec.Code != 200 || strings.Contains(rec.Body.String(), item.ID) {
		t.Fatal("history disclosed across audience")
	}
}
