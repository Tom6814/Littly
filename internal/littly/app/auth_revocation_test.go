package app

import (
	"github.com/labstack/echo/v4"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLogoutRevokesCopiedSessionAndPortOrigin(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)
	defer s.Stop()
	req := httptest.NewRequest("POST", "/littly/api/auth/login", strings.NewReader(`{"token":"test-admin-token"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	cookie := rec.Result().Cookies()[0]
	req = httptest.NewRequest("GET", "/littly/api/config", nil)
	req.AddCookie(cookie)
	req.Header.Set("Origin", "http://example.com:8888")
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("cross port GET %d", rec.Code)
	}
	req = httptest.NewRequest("POST", "/littly/api/auth/logout", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("logout %d", rec.Code)
	}
	req = httptest.NewRequest("GET", "/littly/api/config", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("copied cookie survived %d", rec.Code)
	}
}
