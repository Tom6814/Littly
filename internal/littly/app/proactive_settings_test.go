package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func TestProactiveNativeSwitchesAreIndependentAndSharedWithCompatibility(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, authenticatedTestRequest(method, path, strings.NewReader(body)))
		return rec
	}
	rec := call(http.MethodPatch, "/littly/api/settings/proactive", `{"enabled":false,"heartbeatEnabled":true}`)
	if rec.Code != 200 {
		t.Fatalf("save %d %s", rec.Code, rec.Body.String())
	}
	cfg := s.Config()
	if proactiveNotificationsEnabled(cfg) || !cfg.Heartbeat.Enabled {
		t.Fatal("notification toggle stopped heartbeat or remained enabled")
	}
	rec = call(http.MethodGet, "/littly/api/console/bots/owner", "")
	var compat struct {
		Data struct {
			Bot struct {
				Settings struct {
					Proactive struct {
						Enabled          bool `json:"enabled"`
						HeartbeatEnabled bool `json:"heartbeatEnabled"`
					} `json:"proactive"`
				} `json:"settings"`
			} `json:"bot"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &compat); err != nil {
		t.Fatal(err)
	}
	if compat.Data.Bot.Settings.Proactive.Enabled || !compat.Data.Bot.Settings.Proactive.HeartbeatEnabled {
		t.Fatal("compatibility view combined independent flags")
	}
	rec = call(http.MethodPatch, "/littly/api/console/bots/owner", `{"settings":{"proactive":{"enabled":true,"heartbeatEnabled":false}}}`)
	if rec.Code != 200 {
		t.Fatalf("legacy save %d %s", rec.Code, rec.Body.String())
	}
	if !proactiveNotificationsEnabled(s.Config()) || s.Config().Heartbeat.Enabled {
		t.Fatal("legacy edits do not share independent configuration")
	}
	for _, bad := range []string{`{"quietStart":24}`, `{"quietEnd":-1}`, `{"dailyLimit":1.5}`, `{"minInterval":0}`, `{"enabled":"false"}`, `{"unsupported":true}`} {
		if rec := call(http.MethodPatch, "/littly/api/settings/proactive", bad); rec.Code != 400 {
			t.Errorf("accepted %s: %d", bad, rec.Code)
		}
	}
}

func TestProactiveDisabledSuppressesQueuedNotificationButNotReply(t *testing.T) {
	s := newTestService(t)
	disabled := false
	if err := s.UpdateConfig(func(c *config.Config) { c.Heartbeat.Enabled = true; c.Heartbeat.NotifyEnabled = &disabled }); err != nil {
		t.Fatal(err)
	}
	now := s.Now()
	if err := s.st.Mutate(func(st *store.State) error {
		st.Outbox = append(st.Outbox, store.Outbox{ID: "notify", Kind: "proactive", Channel: "web", PeopleID: OwnerID, ConversationRef: "web:owner", Status: "queued", DueAt: now.Add(-time.Second), Payload: "must-not-notify"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	handle := openTurnForTest(t, s)
	queueTurnReply(t, s, handle, "web", "explicit-reply")
	s.tickOutbox()
	for _, o := range s.st.Snapshot().Outbox {
		if o.ID == "notify" && (o.Status != "cancelled" || o.Attempts != 0) {
			t.Fatalf("disabled notification attempted: %+v", o)
		}
		if o.RefType == "turn" && o.Status != "sent" {
			t.Fatalf("reply suppressed by notification toggle: %+v", o)
		}
	}
}

func TestProactiveSettingsPersistAndLegacyDefault(t *testing.T) {
	var cfg config.Config
	cfg.Heartbeat.Enabled = false
	if proactiveNotificationsEnabled(cfg) {
		t.Fatal("legacy disabled configuration became enabled")
	}
	cfg.Heartbeat.Enabled = true
	if !proactiveNotificationsEnabled(cfg) {
		t.Fatal("legacy enabled configuration changed")
	}
	dir := t.TempDir()
	first := newServiceAt(t, dir)
	p, _ := decodeProactivePatch([]byte(`{"enabled":false,"heartbeatEnabled":true,"quietStart":22,"dailyLimit":7}`))
	if err := first.UpdateConfig(func(c *config.Config) { applyProactivePatch(c, p) }); err != nil {
		t.Fatal(err)
	}
	first.Stop()
	second := newServiceAt(t, dir)
	defer second.Stop()
	saved := second.Config()
	if proactiveNotificationsEnabled(saved) || !saved.Heartbeat.Enabled || saved.Security.QuietStart != "22:00" || saved.Heartbeat.MaxTurnsPerDay != 7 {
		t.Fatal("independent settings lost on restart")
	}
}

func TestHeartbeatCanKeepLivingWithoutNotifying(t *testing.T) {
	s := newTestService(t)
	disabled := false
	if err := s.UpdateConfig(func(c *config.Config) { c.Heartbeat.Enabled = true; c.Heartbeat.NotifyEnabled = &disabled }); err != nil {
		t.Fatal(err)
	}
	var call llm.ToolCall
	call.ID = "heartbeat-verdict"
	call.Type = "function"
	call.Function.Name = "heartbeat_respond"
	call.Function.Arguments = `{"outcome":"progress","notify":true,"summary":"quiet progress"}`
	s.SetLLM(&fakeLLM{responses: []llm.Response{{ToolCalls: []llm.ToolCall{call}}}})
	s.runHeartbeat("fallback", "test")
	st := s.st.Snapshot()
	if len(st.HeartbeatRuns) != 1 || st.HeartbeatRuns[0].Outcome != "progress" {
		t.Fatal("notification permission stopped the heartbeat itself")
	}
	run := st.HeartbeatRuns[0]
	if run.Notify == nil || *run.Notify || !run.NotifySuppressed || len(st.Outbox) != 0 {
		t.Fatalf("disabled notification escaped: run=%+v outbox=%+v", run, st.Outbox)
	}
}
