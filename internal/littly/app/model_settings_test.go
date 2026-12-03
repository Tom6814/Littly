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

func TestNativeModelSettingsShareRedactedCompatibilityContract(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRecorder()
		e.ServeHTTP(r, authenticatedTestRequest(method, path, strings.NewReader(body)))
		return r
	}
	rec := call(http.MethodPut, "/littly/api/settings/ai", `{"format":"openai","baseURL":"http://127.0.0.1:1/v1","apiKey":"round43-test-key","chatModel":"round43-model"}`)
	if rec.Code != 200 {
		t.Fatalf("save %d %s", rec.Code, rec.Body.String())
	}
	native := call(http.MethodGet, "/littly/api/settings/ai", "")
	compat := call(http.MethodGet, "/littly/api/console/settings/ai", "")
	var direct map[string]any
	var old struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(native.Body.Bytes(), &direct); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(compat.Body.Bytes(), &old); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(direct, old.Data) {
		t.Fatal("native and legacy reads disagree")
	}
	if direct["chatModel"] != "round43-model" || direct["apiKey"] != "" || direct["apiKeySet"] != true {
		t.Fatalf("redacted settings=%+v", direct)
	}
	if strings.Contains(native.Body.String(), "round43-test-key") {
		t.Fatal("credential leaked")
	}
	rec = call(http.MethodPut, "/littly/api/settings/ai", `{"chatModel":"changed","apiKey":"***"}`)
	if rec.Code != 200 || s.Config().Brain.APIKey != "round43-test-key" {
		t.Fatal("redacted key placeholder overwrote stored credential")
	}
	before := s.Config()
	rec = call(http.MethodPut, "/littly/api/settings/ai", `{"chatModel":"must-not-save","apiKey":"https://wrong.example/key","growthModel":"must-not-save"}`)
	if rec.Code != 400 {
		t.Fatalf("invalid key accepted: %d", rec.Code)
	}
	if !reflect.DeepEqual(before, s.Config()) {
		t.Fatal("rejected key request partially changed runtime configuration")
	}
	if consoleGrowthModel(s) == "must-not-save" {
		t.Fatal("rejected key request changed growth configuration")
	}
	rec = call(http.MethodPut, "/littly/api/settings/ai", `{"format":"not-a-protocol","growthModel":"must-not-save"}`)
	if rec.Code != 400 || consoleGrowthModel(s) == "must-not-save" {
		t.Fatal("invalid protocol request partially saved growth configuration")
	}
}
