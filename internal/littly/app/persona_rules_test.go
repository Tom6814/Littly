package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/felinics/memoh/internal/littly/agentctx"
	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func TestPersonaRulesNativeAndCompatibilityShareAuthority(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, authenticatedTestRequest(method, path, strings.NewReader(body)))
		return rec
	}
	rec := call(http.MethodPut, "/littly/api/persona-rules", `{"content":"round39-boundary","enabled":false}`)
	if rec.Code != 200 {
		t.Fatalf("save: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(s.promptContext(), "round39-boundary") {
		t.Fatal("disabled rule leaked into Littly prompt")
	}
	t.Setenv("LITTLY_CONFIG", s.cfgPath)
	if strings.Contains(agentctx.SystemSection(), "round39-boundary") {
		t.Fatal("disabled rule leaked into native prompt")
	}
	rec = call(http.MethodGet, "/littly/api/console/persona-rules", "")
	var old struct {
		Data personaRulesView `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &old); err != nil {
		t.Fatal(err)
	}
	if old.Data.Enabled || old.Data.Content != "round39-boundary" {
		t.Fatalf("compat=%+v", old.Data)
	}
	rec = call(http.MethodPut, "/littly/api/console/persona-rules", `{"content":"round39-next","enabled":true}`)
	if rec.Code != 200 {
		t.Fatalf("compat save: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(s.promptContext(), "round39-next") || !strings.Contains(agentctx.SystemSection(), "round39-next") {
		t.Fatal("enabled rule not shared with both prompts")
	}
	rec = call(http.MethodGet, "/littly/api/persona-rules", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"enabled":true`) {
		t.Fatalf("native read: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPersonaRulesAdoptsLegacyDisabledSetting(t *testing.T) {
	dir := t.TempDir()
	first := newServiceAt(t, dir)
	// Simulate an old config with the toggle stored only in console.v1.
	cfg := first.Config()
	cfg.Person.RulesEnabled = nil
	cfg.Person.Boundaries = "legacy-boundary"
	if err := first.st.Mutate(func(st *store.State) error {
		d, err := readConsole(st)
		if err != nil {
			return err
		}
		d.Settings["rules.enabled"] = false
		raw, _ := json.Marshal(d)
		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			return err
		}
		st.Meta["console.v1"] = value
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	first.Stop()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	second := newServiceAt(t, dir)
	defer second.Stop()
	if second.Config().Person.RulesEnabled == nil || second.personaRules().Enabled {
		t.Fatal("legacy disabled toggle not adopted")
	}
	if strings.Contains(second.promptContext(), "legacy-boundary") {
		t.Fatal("legacy rule re-enabled during migration")
	}
}

func TestPersonaRulesFailedSaveDoesNotChangeEffectiveState(t *testing.T) {
	s := newTestService(t)
	enabled := true
	if err := s.savePersonaRules(personaRulesInput{Content: "before", Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	original := s.cfgPath
	defer func() { s.cfgPath = original }()
	s.cfgPath = filepath.Join(t.TempDir(), "missing", "config.json")
	enabled = false
	if err := s.savePersonaRules(personaRulesInput{Content: "after", Enabled: &enabled}); err == nil {
		t.Fatal("broken save succeeded")
	}
	if got := s.personaRules(); got.Content != "before" || !got.Enabled {
		t.Fatalf("effective state changed after failed write: %+v", got)
	}
}

func TestConfigurationClonePreservesChannelMap(t *testing.T) {
	s := newTestService(t)
	cfg := s.Config()
	if cfg.Channels.Connections == nil {
		t.Fatal("configuration copy lost its empty channel map")
	}
	if err := s.UpdateConfig(func(c *config.Config) { c.Channels.Connections["telegram"] = config.ChannelConnection{Enabled: false} }); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Config().Channels.Connections["telegram"]; !ok {
		t.Fatal("configuration edit lost channel map entry")
	}
}
