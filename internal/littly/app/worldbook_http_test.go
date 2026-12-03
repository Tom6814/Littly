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

func TestWorldbookNativeContractUsesSameEntriesAndMatcher(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, authenticatedTestRequest(method, path, strings.NewReader(body)))
		return rec
	}
	rec := call(http.MethodPost, "/littly/api/world-entries", `{"keys":["coffee"],"content":"world-native-marker","probability":100,"position":"before","enabled":true}`)
	if rec.Code != 200 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Entry consoleWorldEntry `json:"entry"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	id := created.Entry.ID
	if id == "" {
		t.Fatal("missing generated identity")
	}
	native := call(http.MethodGet, "/littly/api/world-entries", "")
	compat := call(http.MethodGet, "/littly/api/console/world-entries", "")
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
		t.Fatal("native and compatibility lists disagree")
	}
	prompt := func() string {
		return s.PromptForTurn(s.PreviewContext(scopeForChat(OwnerID, OwnerID, "web", "web:owner", "private")), nil, "coffee", "")
	}
	if !strings.Contains(prompt(), "world-native-marker") {
		t.Fatal("native-created entry is missing from real turn prompt")
	}
	test := call(http.MethodPost, "/littly/api/world-entries/test", `{"current":"coffee","sample":true}`)
	if test.Code != 200 || !strings.Contains(test.Body.String(), `"injectedIds":["`+id+`"]`) {
		t.Fatalf("test: %d %s", test.Code, test.Body.String())
	}
	rec = call(http.MethodPatch, "/littly/api/world-entries/"+id, `{"enabled":false}`)
	if rec.Code != 200 || strings.Contains(prompt(), "world-native-marker") {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodPatch, "/littly/api/console/world-entries/"+id, `{"enabled":true}`)
	if rec.Code != 200 || !strings.Contains(prompt(), "world-native-marker") {
		t.Fatal("compatibility edit did not affect native prompt")
	}
	rec = call(http.MethodPatch, "/littly/api/world-entries/"+id, `{"probability":101}`)
	if rec.Code != 400 {
		t.Fatalf("invalid probability accepted: %d", rec.Code)
	}
	if !strings.Contains(prompt(), "world-native-marker") {
		t.Fatal("rejected edit changed stored entry")
	}
	rec = call(http.MethodDelete, "/littly/api/world-entries/"+id, "")
	if rec.Code != 200 || strings.Contains(prompt(), "world-native-marker") {
		t.Fatal("deleted entry still injected")
	}
	rec = call(http.MethodDelete, "/littly/api/world-entries/"+id, "")
	if rec.Code != 404 {
		t.Fatalf("missing entry delete: %d", rec.Code)
	}
}

func TestWorldbookNativeRouteRequiresOwnerSession(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/littly/api/world-entries", nil))
	if rec.Code != 401 {
		t.Fatalf("unauthenticated list=%d", rec.Code)
	}
}
