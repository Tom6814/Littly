package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
)

func TestOnboardingNativeCompletionIsAuthoritative(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)
	call := func(method, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, authenticatedTestRequest(method, path, nil))
		return rec
	}
	if rec := call(http.MethodPost, "/littly/api/onboarding/complete"); rec.Code != 409 {
		t.Fatalf("completion without model: %d %s", rec.Code, rec.Body.String())
	}
	rec := call(http.MethodGet, "/littly/api/onboarding")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"completed":false`) {
		t.Fatalf("failed completion persisted: %d %s", rec.Code, rec.Body.String())
	}
	s.SetLLM(&fakeLLM{})
	if rec := call(http.MethodPost, "/littly/api/onboarding/complete"); rec.Code != 200 {
		t.Fatalf("completion: %d %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodGet, "/littly/api/console/onboarding")
	var old struct {
		Data struct {
			Completed bool `json:"completed"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &old); err != nil {
		t.Fatal(err)
	}
	if !old.Data.Completed {
		t.Fatal("native completion absent from compatibility state")
	}
	if rec := call(http.MethodPost, "/littly/api/onboarding/reset"); rec.Code != 200 {
		t.Fatalf("reset: %d", rec.Code)
	}
	rec = call(http.MethodGet, "/littly/api/onboarding")
	if !strings.Contains(rec.Body.String(), `"completed":false`) {
		t.Fatal("reset did not clear server completion flag")
	}
}

func TestOnboardingModelTestDoesNotSaveCredentials(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"local","model":"local-model","object":"chat.completion","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer stub.Close()
	before := s.Config().Brain
	body := fmt.Sprintf(`{"baseUrl":%q,"apiKey":"test-only-key","model":"local-model"}`, stub.URL+"/v1")
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodPost, "/littly/api/onboarding/test-model", strings.NewReader(body)))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("model test: %d %s", rec.Code, rec.Body.String())
	}
	if s.Config().Brain != before {
		t.Fatal("connection test saved candidate credentials")
	}
	failed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		fmt.Fprint(w, `{"error":{"message":"sensitive-provider-echo"}}`)
	}))
	defer failed.Close()
	body = fmt.Sprintf(`{"baseUrl":%q,"apiKey":"test-only-key","model":"local-model"}`, failed.URL+"/v1")
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodPost, "/littly/api/onboarding/test-model", strings.NewReader(body)))
	if rec.Code != 502 || !strings.Contains(rec.Body.String(), `"ok":false`) {
		t.Fatalf("failed test: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "sensitive-provider-echo") || strings.Contains(rec.Body.String(), "test-only-key") {
		t.Fatal("provider failure exposed credentials or unsanitized provider error")
	}
}
