package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func TestNativeMemoryRecordsFilteringAndTombstoneRoundTrip(t *testing.T) {
	s := newTestService(t)
	owned, err := s.addMemory(store.Memory{Title: "owner-title", Body: "owner-visible-body", Domain: "life", Visibility: "relationship", VisibilityPeopleID: OwnerID, PeopleIDs: []string{OwnerID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.addMemory(store.Memory{Title: "alice-title", Body: "alice-private-body", Domain: "life", Visibility: "relationship", VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"}}); err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	NewHandler(s).Register(e)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, authenticatedTestRequest(method, path, strings.NewReader(body)))
		return rec
	}
	rec := call(http.MethodGet, "/littly/api/memory/records", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "owner-visible-body") || strings.Contains(rec.Body.String(), "alice-private-body") {
		t.Fatalf("visible records %d %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodGet, "/littly/api/memory/records?sender=alice", "")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "alice-private-body") || strings.Contains(rec.Body.String(), "owner-visible-body") {
		t.Fatal("sender filter widened disclosure or returned another person")
	}
	for _, offset := range []string{"-1", "bad", "99999999999999999999999"} {
		if rec := call(http.MethodGet, "/littly/api/memory/entries?offset="+offset, ""); rec.Code != 400 {
			t.Fatalf("bad offset %s: %d", offset, rec.Code)
		}
	}
	rec = call(http.MethodPatch, "/littly/api/memory/records/"+owned.ID, `{"content":"updated-owner-body"}`)
	if rec.Code != 200 {
		t.Fatalf("edit %d %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodDelete, "/littly/api/memory/records/"+owned.ID+"/unknown-action", "")
	if rec.Code != 404 {
		t.Fatalf("unknown action performed a deletion: %d", rec.Code)
	}
	rec = call(http.MethodDelete, "/littly/api/memory/records/"+owned.ID, "")
	if rec.Code != 200 {
		t.Fatalf("delete %d %s", rec.Code, rec.Body.String())
	}
	if err := s.st.Mutate(func(st *store.State) error {
		history, _, err := consoleMemoryRecords(st)
		if err != nil {
			return err
		}
		record := history[owned.ID]
		record.Memory.Status = "superseded"
		history[owned.ID] = record
		st.Meta["console.memory_history"] = history
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	rec = call(http.MethodGet, "/littly/api/memory/records?includeDeleted=true", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), owned.ID) || !strings.Contains(rec.Body.String(), `"deleted":true`) {
		t.Fatalf("history %d %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodGet, "/littly/api/memory/entries?domain=history&contactId=owner", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), owned.ID) {
		t.Fatalf("superseded tombstone hidden from owner: %d %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodPost, "/littly/api/memory/records/"+owned.ID+"/restore", "")
	if rec.Code != 200 {
		t.Fatalf("restore %d %s", rec.Code, rec.Body.String())
	}
	var restored store.Memory
	foundRestored := false
	for _, memory := range s.st.Snapshot().Memories {
		if memory.ID == owned.ID {
			restored, foundRestored = memory, true
		}
	}
	if !foundRestored || restored.Status != "active" {
		t.Fatalf("restored tombstone status=%q found=%v", restored.Status, foundRestored)
	}
	rec = call(http.MethodGet, "/littly/api/console/memories", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "updated-owner-body") {
		t.Fatal("native restore absent from compatibility reader")
	}
}

func TestMemoryVersionHTTPDoesNotExposePreviouslyPrivateRevision(t *testing.T) {
	s := newTestService(t)
	private, err := s.addMemory(store.Memory{Title: "private-version", Body: "version-secret-body", Domain: "life", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	published := private
	published.Title = "public-version"
	published.Body = "published-body"
	published.Visibility = "public"
	published.Version++
	if err := s.persistMemory(published, false, func(st *store.State) error {
		for i := range st.Memories {
			if st.Memories[i].ID == private.ID {
				st.Memories[i] = published
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	NewHandler(s).Register(e)
	for _, path := range []string{"/littly/api/memory/entries/" + private.ID + "/history", "/littly/api/console/memory/entries/" + private.ID + "/history"} {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, authenticatedTestRequest(http.MethodGet, path, nil))
		if rec.Code != 200 || strings.Contains(rec.Body.String(), "version-secret-body") {
			t.Fatalf("private history exposed %d %s", rec.Code, rec.Body.String())
		}
	}
}
