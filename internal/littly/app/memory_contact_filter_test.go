package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func TestMemoryContactIDNarrowsListsProfileSearchAndDetails(t *testing.T) {
	s := newTestService(t)
	create := func(title, body, visibility, person string) store.Memory {
		t.Helper()
		m, err := s.addMemory(store.Memory{Title: title, Body: body, Domain: "life", Visibility: visibility, VisibilityPeopleID: person, PeopleIDs: []string{person}})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	alice := create("Alice public", "alice-visible-marker", "public", "alice")
	create("Bob public", "bob-visible-marker", "public", "bob")
	create("Alice private", "alice-secret-marker", "relationship", "alice")
	e := echo.New()
	NewHandler(s).Register(e)
	get := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRecorder()
		e.ServeHTTP(r, authenticatedTestRequest(http.MethodGet, path, nil))
		return r
	}
	for _, path := range []string{"/littly/api/memory/entries", "/littly/api/memory/records", "/littly/api/memory/search", "/littly/api/memory/profile", "/littly/api/console/memory/profile"} {
		r := get(path + "?contactId=alice")
		if r.Code != 200 || !strings.Contains(r.Body.String(), "alice-visible-marker") || strings.Contains(r.Body.String(), "bob-visible-marker") || strings.Contains(r.Body.String(), "alice-secret-marker") {
			t.Fatalf("contact filter %s: %d %s", path, r.Code, r.Body.String())
		}
	}
	for _, path := range []string{"/littly/api/memory/entries/" + alice.ID, "/littly/api/memory/entries/" + alice.ID + "/history"} {
		if r := get(path + "?contactId=bob"); r.Code != 404 {
			t.Fatalf("cross-contact detail %s: %d", path, r.Code)
		}
	}
	if r := get("/littly/api/memory/entries?contactId=alice&sender=bob"); r.Code != 400 {
		t.Fatalf("conflicting filters accepted: %d", r.Code)
	}
	if r := get("/littly/api/memory/profile?botId=other"); r.Code != 403 {
		t.Fatalf("foreign persona accepted: %d", r.Code)
	}
	r := get("/littly/api/memory/domains?contactId=alice")
	var domains struct {
		Domains []struct {
			Count int `json:"count"`
		} `json:"domains"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &domains); err != nil {
		t.Fatal(err)
	}
	if len(domains.Domains) != 1 || domains.Domains[0].Count != 1 {
		t.Fatalf("domain counts widened contact view: %s", r.Body.String())
	}
}

func TestMemoryProfileSummaryBoundsActualOutputAndReportsTruncation(t *testing.T) {
	s := newTestService(t)
	if _, err := s.addMemory(store.Memory{Title: "long summary", Body: strings.Repeat("字", 9000), Domain: "life", Visibility: "public", PeopleIDs: []string{OwnerID}}); err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	NewHandler(s).Register(e)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodGet, "/littly/api/memory/profile?contactId=owner", nil))
	var out struct {
		Content   string `json:"content"`
		Truncated bool   `json:"truncated"`
		Count     int    `json:"entryCount"`
		Mode      string `json:"mode"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len([]rune(out.Content)) != 8000 || !out.Truncated || out.Count != 1 || out.Mode != "visible-memory-summary" {
		t.Fatalf("summary runes=%d truncated=%v count=%d mode=%s", len([]rune(out.Content)), out.Truncated, out.Count, out.Mode)
	}
}
