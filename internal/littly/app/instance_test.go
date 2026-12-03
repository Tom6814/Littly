package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/labstack/echo/v4"
)

func TestInstanceIdentityIsSingleAndContainsNoPrivateConfiguration(t *testing.T) {
	s := newTestService(t)
	if err := s.UpdateConfig(func(c *config.Config) {
		c.Person.Name = "实例小璃"
		c.Person.Self = "private-self-marker"
		c.Person.Boundaries = "private-rules-marker"
		c.Brain.APIKey = "private-key-marker"
	}); err != nil {
		t.Fatal(err)
	}
	s.SetLLM(nil) // This identity test never performs a model request.
	e := echo.New()
	NewHandler(s).Register(e)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodGet, "/littly/api/instance", nil))
	if rec.Code != 200 {
		t.Fatalf("instance %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Mode   string `json:"mode"`
		Person struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"person"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Mode != "single-person" || body.Person.ID != OwnerID || body.Person.Name != "实例小璃" {
		t.Fatalf("body=%+v", body)
	}
	for _, secret := range []string{"private-self-marker", "private-rules-marker", "private-key-marker"} {
		if strings.Contains(rec.Body.String(), secret) {
			t.Fatalf("identity projection exposed %s", secret)
		}
	}
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/littly/api/instance", nil))
	if rec.Code != 401 {
		t.Fatalf("unauthorized identity read %d", rec.Code)
	}
}
