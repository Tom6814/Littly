package app

import (
	"bytes"
	"encoding/json"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
)

func TestCharacterNativeEditExportAndImport(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, authenticatedTestRequest(method, path, strings.NewReader(body)))
		return rec
	}
	rec := call(http.MethodPatch, "/littly/api/characters/owner", `{"name":"原生角色","card":{"description":"card-description","personality":"card-self","scenario":"card-style","first_mes":"first-message"}}`)
	if rec.Code != 200 {
		t.Fatalf("edit %d %s", rec.Code, rec.Body.String())
	}
	self, err := s.vault.ReadSelf()
	if err != nil || !strings.Contains(self, "card-self") {
		t.Fatalf("SELF update %q %v", self, err)
	}
	export := call(http.MethodGet, "/littly/api/characters/owner/export-png", "")
	if export.Code != 200 || !strings.Contains(export.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("download %d %s", export.Code, export.Body.String())
	}
	if _, err := png.Decode(bytes.NewReader(export.Body.Bytes())); err != nil {
		t.Fatal(err)
	}
	card, err := consolePNGCard(export.Body.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if card["name"] != "原生角色" || card["personality"] != "card-self" || card["first_mes"] != "first-message" {
		t.Fatalf("exported card=%+v", card)
	}
	rec = call(http.MethodPatch, "/littly/api/characters/owner", `{"name":"changed","card":{"personality":"changed-self"}}`)
	if rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "character.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(export.Body.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := authenticatedTestRequest(http.MethodPost, "/littly/api/characters/import-png", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("import %d %s", rec.Code, rec.Body.String())
	}
	if s.Config().Person.Name != "原生角色" || s.Config().Person.Self != "card-self" {
		t.Fatal("import did not restore persona")
	}
	compat := call(http.MethodGet, "/littly/api/console/characters/owner", "")
	var old struct {
		Data struct {
			Character map[string]any `json:"character"`
		} `json:"data"`
	}
	if err := json.Unmarshal(compat.Body.Bytes(), &old); err != nil {
		t.Fatal(err)
	}
	if old.Data.Character["name"] != "原生角色" {
		t.Fatal("compatibility reader did not observe native import")
	}
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/littly/api/characters/owner/export-png", nil))
	if rec.Code != 401 {
		t.Fatalf("unauthorized export %d", rec.Code)
	}
	rec = call(http.MethodPatch, "/littly/api/characters/owner", `{"name":""}`)
	if rec.Code != 400 || s.Config().Person.Name != "原生角色" {
		t.Fatal("invalid edit altered persona")
	}
}
