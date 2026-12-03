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

func TestContactNativeCombinedEditAndCompatibility(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("telegram", "alice-contact", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := s.EnsureContact("telegram", "bob-contact", "Bob")
	if err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	NewHandler(s).Register(e)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, authenticatedTestRequest(method, path, strings.NewReader(body)))
		return rec
	}
	body := `{"name":"Alice edited","brief":"new brief","profile":{"note":"new note"},"timezone":"Asia/Tokyo"}`
	rec := call(http.MethodPatch, "/littly/api/contacts/"+alice.ID, body)
	if rec.Code != 200 {
		t.Fatalf("edit %d %s", rec.Code, rec.Body.String())
	}
	got, _ := s.st.GetPerson(alice.ID)
	if got.DisplayName != "Alice edited" || got.Brief != "new brief" || !strings.Contains(got.Notes, "new note") || got.Timezone != "Asia/Tokyo" || !got.TimezoneExplicit {
		t.Fatalf("combined edit lost fields: %+v", got)
	}
	other, _ := s.st.GetPerson(bob.ID)
	if !reflect.DeepEqual(other, bob) {
		t.Fatal("editing Alice changed Bob")
	}
	native := call(http.MethodGet, "/littly/api/contacts/"+alice.ID, "")
	compat := call(http.MethodGet, "/littly/api/console/contacts/"+alice.ID, "")
	var direct any
	var old struct {
		Data any `json:"data"`
	}
	if err := json.Unmarshal(native.Body.Bytes(), &direct); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(compat.Body.Bytes(), &old); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(direct, old.Data) {
		t.Fatal("contact interfaces disagree")
	}
	rec = call(http.MethodPatch, "/littly/api/contacts/"+alice.ID, `{"isOwner":true,"name":"must not save"}`)
	if rec.Code != 400 {
		t.Fatalf("owner promotion code=%d", rec.Code)
	}
	after, _ := s.st.GetPerson(alice.ID)
	if !reflect.DeepEqual(got, after) {
		t.Fatal("rejected promotion changed contact")
	}
	rec = call(http.MethodPatch, "/littly/api/contacts/"+alice.ID, `{"name":"must not save","timezone":"Invalid/Timezone"}`)
	if rec.Code != 400 {
		t.Fatalf("invalid timezone=%d", rec.Code)
	}
	after, _ = s.st.GetPerson(alice.ID)
	if !reflect.DeepEqual(got, after) {
		t.Fatal("rejected timezone changed contact")
	}
}

func TestContactOwnerRejectedBlockDoesNotPartiallyUpdateTimezone(t *testing.T) {
	s := newTestService(t)
	before := s.Person()
	e := echo.New()
	NewHandler(s).Register(e)
	req := authenticatedTestRequest(http.MethodPatch, "/littly/api/contacts/owner", strings.NewReader(`{"blocked":true,"timezone":"America/New_York","name":"must-not-change"}`))
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Fatalf("owner block=%d %s", rec.Code, rec.Body.String())
	}
	if after := s.Person(); !reflect.DeepEqual(before, after) {
		t.Fatal("rejected owner block still changed timezone/name")
	}
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/littly/api/contacts", nil))
	if rec.Code != 401 {
		t.Fatalf("unauthed contacts=%d", rec.Code)
	}
}
