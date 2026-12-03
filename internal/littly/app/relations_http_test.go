package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
)

func TestNativeRelationProfileCorrectionRetainsHistoryAndPersonScope(t *testing.T) {
	s := newTestService(t)
	addPerson(t, s, "alice", "Alice")
	addPerson(t, s, "bob", "Bob")
	e := echo.New()
	NewHandler(s).Register(e)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, authenticatedTestRequest(method, path, strings.NewReader(body)))
		return rec
	}
	rec := call(http.MethodPost, "/littly/api/relations/profile", `{"personId":"alice","attribute":"nickname","value":"Ali","source":"user_profile"}`)
	if rec.Code != 200 {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	read := func(path string) []map[string]any {
		t.Helper()
		rec := call(http.MethodGet, path, "")
		if rec.Code != 200 {
			t.Fatalf("read %d %s", rec.Code, rec.Body.String())
		}
		var data struct {
			Items []map[string]any `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		return data.Items
	}
	rows := read("/littly/api/relations/profile?personId=alice")
	if len(rows) != 1 {
		t.Fatalf("profile=%+v", rows)
	}
	id := rows[0]["id"].(string)
	rec = call(http.MethodPost, "/littly/api/relations/profile", `{"itemId":"`+id+`","feedback":"correct","value":"Alice corrected"}`)
	if rec.Code != 200 {
		t.Fatalf("correct %d %s", rec.Code, rec.Body.String())
	}
	rows = read("/littly/api/relations/profile?personId=alice")
	if rows[0]["value"] != "Alice corrected" || rows[0]["confidence"] != "certain" || rows[0]["revision"].(float64) < 2 {
		t.Fatalf("correction lost provenance=%+v", rows)
	}
	if len(read("/littly/api/relations/profile?personId=bob")) != 0 {
		t.Fatal("Alice profile leaked into Bob")
	}
	rec = call(http.MethodPost, "/littly/api/relations/profile", `{"itemId":"`+id+`","feedback":"not_about_me"}`)
	if rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	rows = read("/littly/api/relations/profile?personId=alice")
	if len(rows) != 1 || rows[0]["status"] != "rejected" || len(s.ActiveProfileItems("alice")) != 0 {
		t.Fatal("rejected profile erased history or stayed active")
	}
	for _, path := range []string{"/littly/api/relations/profile?personId=missing", "/littly/api/relations/heart-trace?personId=missing"} {
		if rec := call(http.MethodGet, path, ""); rec.Code != 404 {
			t.Fatalf("missing person %s: %d", path, rec.Code)
		}
	}
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/littly/api/relations/profile?personId=alice", nil))
	if rec.Code != 401 {
		t.Fatalf("unauthenticated profile %d", rec.Code)
	}
}

func TestNativeRelationsRejectForeignIdentityAndUpsertSamePair(t *testing.T) {
	s := newTestService(t)
	addPerson(t, s, "alice", "Alice")
	addPerson(t, s, "bob", "Bob")
	e := echo.New()
	NewHandler(s).Register(e)
	call := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, authenticatedTestRequest(http.MethodPost, "/littly/api/relations", strings.NewReader(body)))
		return rec
	}
	for _, body := range []string{`{"fromContactId":"alice","toContactId":"bob","type":"friends"}`, `{"fromContactId":"alice","toContactId":"bob","type":"colleagues"}`} {
		if rec := call(body); rec.Code != 200 {
			t.Fatalf("upsert %d %s", rec.Code, rec.Body.String())
		}
	}
	snapshot := s.st.Snapshot()
	rows, err := consoleReadRelations(&snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Type != "colleagues" {
		t.Fatalf("pair upsert=%+v", rows)
	}
	if rec := call(`{"botId":"other","fromContactId":"alice","toContactId":"bob","type":"bad"}`); rec.Code != 403 {
		t.Fatalf("foreign bot=%d", rec.Code)
	}
	if rec := call(`{"fromContactId":"alice","toContactId":"missing","type":"bad"}`); rec.Code != 404 {
		t.Fatalf("missing endpoint=%d", rec.Code)
	}
}

func TestNativeRelationshipFocusUsesSamePositionsAsCompatibility(t *testing.T) {
	s := newTestService(t)
	addPerson(t, s, "alice", "Alice")
	e := echo.New()
	NewHandler(s).Register(e)
	request := authenticatedTestRequest(http.MethodPost, "/littly/api/relations/focus", strings.NewReader(`{"personId":"alice","action":"place","reason":"native test"}`))
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, request)
	if rec.Code != 200 {
		t.Fatalf("place %d %s", rec.Code, rec.Body.String())
	}
	get := func(path string) map[string]any {
		t.Helper()
		r := httptest.NewRecorder()
		e.ServeHTTP(r, authenticatedTestRequest(http.MethodGet, path, nil))
		if r.Code != 200 {
			t.Fatalf("read %d %s", r.Code, r.Body.String())
		}
		var value map[string]any
		if err := json.Unmarshal(r.Body.Bytes(), &value); err != nil {
			t.Fatal(err)
		}
		if data, ok := value["data"].(map[string]any); ok {
			return data
		}
		return value
	}
	direct := get("/littly/api/relations/focus")
	legacy := get("/littly/api/console/relations/focus")
	if !reflect.DeepEqual(direct, legacy) {
		t.Fatal("focus positions differ between routes")
	}
	if positions, ok := direct["positions"].([]any); !ok || len(positions) == 0 {
		t.Fatalf("missing focus position: %+v", direct)
	}
}
