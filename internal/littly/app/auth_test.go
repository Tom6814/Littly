package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
)

func TestAPIRequiresIdentity(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)
	defer s.Stop()
	for _, path := range []string{"/littly/api/bootstrap", "/littly/api/config", "/littly/api/browser/cookies", "/littly/api/call/token"} {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != 401 {
			t.Fatalf("anonymous %s status %d", path, rec.Code)
		}
	}
	req := httptest.NewRequest("POST", "/littly/api/auth/login", strings.NewReader(`{"token":"test-admin-token"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != 200 || len(rec.Result().Cookies()) == 0 {
		t.Fatalf("login %d %s", rec.Code, rec.Body.String())
	}
	cookie := rec.Result().Cookies()[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("session cookie attributes")
	}
	req = httptest.NewRequest("GET", "/littly/api/bootstrap", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("authenticated %d", rec.Code)
	}
	req = httptest.NewRequest("PUT", "/littly/api/config", strings.NewReader(`{}`))
	req.AddCookie(cookie)
	req.Header.Set("Origin", "http://example.com:8089")
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("cross origin status %d", rec.Code)
	}
}

func TestBridgeIdentityHasNarrowScope(t *testing.T) {
	t.Setenv("LITTLY_BRIDGE_TOKEN", "test-bridge-token")
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)
	defer s.Stop()
	req := httptest.NewRequest("POST", "/littly/api/channel/inbound", strings.NewReader(`{}`))
	req.Header.Set("X-Littly-Bridge-Token", "test-bridge-token")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Fatalf("bridge admission %d", rec.Code)
	}
	req = httptest.NewRequest("GET", "/littly/api/config", nil)
	req.Header.Set("X-Littly-Bridge-Token", "test-bridge-token")
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("bridge escaped scope: %d", rec.Code)
	}
}
