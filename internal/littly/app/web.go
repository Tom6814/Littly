package app

import (
	"context"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/store"
)

//go:embed web/*
var webFS embed.FS

// Handler mounts the Littly six-surface UI and API on the Memoh server.
// It is registered as a core server handler (server.Handler), not a separate
// service: one process, one person, one state.
type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

func (h *Handler) Register(e *echo.Echo) {
	e.Use(h.authenticate)
	e.POST("/littly/api/auth/login", h.authLogin)
	e.GET("/littly/api/auth/status", h.authStatus)
	e.GET("/littly/api/auth/session", h.authStatus)
	e.POST("/littly/api/auth/logout", h.authLogout)
	h.svc.Start()
	g := e.Group("/littly")
	g.GET("", func(c echo.Context) error { return c.Redirect(http.StatusFound, "/littly/") })
	// The product console is the Vue build in LITTLY_UI_DIST. Serving it here
	// (not only in cmd/littly) is what lets the server entry be the one product:
	// the same binary exposes the API and the pages a person actually uses.
	if dir := strings.TrimSpace(os.Getenv("LITTLY_UI_DIST")); dir != "" {
		g.Static("/assets", filepath.Join(dir, "assets"))
		g.File("/shim.js", filepath.Join(dir, "shim.js"))
		index := func(c echo.Context) error {
			return c.File(filepath.Join(dir, "index.html"))
		}
		g.GET("/", index)
		g.GET("/*", func(c echo.Context) error {
			rel := strings.TrimPrefix(c.Param("*"), "/")
			if rel == "" || strings.HasPrefix(rel, "api/") {
				return echo.ErrNotFound
			}
			// Deep links such as /littly/today are client routes; files keep
			// their real 404 instead of being masked by the app shell.
			if strings.Contains(filepath.Base(rel), ".") {
				return echo.ErrNotFound
			}
			return index(c)
		})
	} else {
		g.GET("/", func(c echo.Context) error {
			b, err := webFS.ReadFile("web/index.html")
			if err != nil {
				return c.String(500, "ui missing")
			}
			return c.Blob(200, "text/html; charset=utf-8", b)
		})
		g.GET("/app.js", func(c echo.Context) error {
			b, _ := webFS.ReadFile("web/app.js")
			return c.Blob(200, "text/javascript; charset=utf-8", b)
		})
		g.GET("/style.css", func(c echo.Context) error {
			b, _ := webFS.ReadFile("web/style.css")
			return c.Blob(200, "text/css; charset=utf-8", b)
		})
	}
	api := g.Group("/api")
	api.Any("/wechat/*", h.wechatProxy)
	api.GET("/audio/:name", h.BusinessAudio)
	h.RegisterConsole(e)
	api.GET("/health", h.health)
	api.GET("/instance", h.instance)
	api.GET("/host/approvals", h.hostApprovals)
	api.GET("/host/mcp", h.hostMCPConnections)
	api.POST("/host/approvals/:id", h.hostApprovals)
	api.GET("/memory/dream/status", func(c echo.Context) error { return h.memoryDreamStatusHTTP(c, false) })
	api.POST("/memory/staging/consolidate", func(c echo.Context) error { return h.memoryConsolidateHTTP(c, false) })
	api.Any("/memory/records", h.memoryRecordsRoute)
	api.Any("/memory/records/*", h.memoryRecordsRoute)
	api.Any("/memory/:view", h.memoryIndexRoute)
	api.Any("/memory/entries/:id", h.memoryEntryRoute)
	api.Any("/memory/entries/:id/:action", h.memoryEntryRoute)
	api.Any("/relations", func(c echo.Context) error { return h.relationsHTTP(c, false) })
	api.Any("/relations/focus", func(c echo.Context) error { return h.focusHTTP(c, false) })
	api.Any("/relations/profile", func(c echo.Context) error { return h.profileHTTP(c, false) })
	api.Any("/relations/heart-trace", func(c echo.Context) error { return h.heartTracesHTTP(c, false) })
	api.Any("/contacts", h.contactsRoute)
	api.Any("/contacts/:id", h.contactsRoute)
	api.GET("/stats/activity", h.activityStats)
	api.Any("/settings/proactive", h.proactiveSettings)
	api.Any("/scheduled-messages", h.scheduleRoute)
	api.Any("/scheduled-messages/:id", h.scheduleRoute)
	api.Any("/settings/ai", h.modelSettingsRoute)
	api.Any("/onboarding", h.onboardingRoute)
	api.Any("/onboarding/:action", h.onboardingRoute)
	api.GET("/extensions", h.extensions)
	api.POST("/extensions/:id", h.extensionToggle)
	api.PUT("/extensions/:id/config", h.extensionConfig)
	e.GET("/littly/api/ready", h.ready)
	api.GET("/bootstrap", h.bootstrap)
	api.GET("/config", h.getConfig)
	api.PUT("/config", h.putConfig)
	api.GET("/today", h.today)
	api.GET("/messages", h.messages)
	api.POST("/chat", h.chat)
	api.POST("/test-model", h.testModel)
	api.GET("/memories", h.memories)
	api.POST("/memories", h.memoriesCreate)
	api.Any("/characters", h.characterRoute)
	api.Any("/characters/:id", h.characterRoute)
	api.GET("/characters/owner/export-png", h.characterExport)
	api.POST("/characters/import-png", h.characterImport)
	api.Any("/world-entries", h.worldbookRoute)
	api.Any("/world-entries/:id", h.worldbookRoute)
	api.GET("/persona-rules", h.personaRulesGet)
	api.PUT("/persona-rules", h.personaRulesPut)
	api.GET("/whispers", h.whispers)
	api.DELETE("/whispers/:id", h.whisperDelete)
	api.GET("/diaries", h.diaries)
	api.GET("/diaries/:id", h.diary)
	api.POST("/diaries/write", h.diaryWrite)
	api.DELETE("/diaries/:id", h.diaryDelete)
	api.GET("/people", h.people)
	api.POST("/people", h.peopleCreate)
	api.GET("/people/:id", h.person)
	api.POST("/people/:id/important", h.personImportant)
	api.POST("/people/:id/tier", h.personTier)
	api.POST("/people/:id/archive", h.personArchive)
	api.GET("/archive", h.archive)
	api.POST("/archive/:id/restore", h.archiveRestore)
	api.GET("/activities", h.activities)
	api.POST("/activities/run", h.activityRun)
	api.GET("/artifacts", h.artifacts)
	api.GET("/files", h.files)
	api.GET("/files/content", h.fileContent)
	api.GET("/files/raw", h.fileRaw)
	api.PUT("/files/content", h.fileWrite)
	api.POST("/terminal", h.terminal)
	api.GET("/snapshots", h.snapshots)
	api.POST("/snapshots", h.snapshotCreate)
	api.POST("/snapshots/:id/restore", h.snapshotRestore)
	api.GET("/approvals", h.approvals)
	api.POST("/approvals/:id/approve", h.approve)
	api.POST("/approvals/:id/deny", h.deny)
	api.POST("/browser", h.browser)
	api.GET("/browser/status", h.browserStatus)
	api.POST("/browser/eval", h.browserEval)
	api.POST("/browser/cookies", h.browserCookies)
	api.GET("/events", h.events)
	api.GET("/heartbeat", h.heartbeatInfo)
	api.POST("/heartbeat", h.heartbeatControl)
	api.POST("/dream", h.dream)
	api.GET("/world", h.world)
	api.GET("/connections", h.connections)
	api.PUT("/connections/:type", h.connectionUpdate)
	api.POST("/channel/inbound", h.channelInbound)
	api.POST("/channel/bind-owner", h.channelBindOwner)
	api.POST("/call/token", h.callToken)
	api.POST("/call/turn", h.callTurn)
	api.GET("/call/config", h.callConfig)
	api.POST("/call/ended", h.callEnded)
}

func (h *Handler) health(c echo.Context) error {
	return c.JSON(200, h.svc.Health())
}

func (h *Handler) bootstrap(c echo.Context) error {
	cfg := h.svc.Config().Redacted()
	p := h.svc.Person()
	return c.JSON(200, map[string]any{
		"person":         map[string]any{"id": p.ID, "name": p.DisplayName, "nickname": p.Nickname, "timezone": p.Timezone, "traits": cfg.Person.Traits, "self": cfg.Person.Self, "style": cfg.Person.Style, "boundaries": cfg.Person.Boundaries, "bio": cfg.Person.Bio},
		"model":          map[string]any{"model": cfg.Brain.Model, "base_url": cfg.Brain.BaseURL, "temperature": cfg.Brain.Temperature},
		"heartbeat":      map[string]any{"enabled": cfg.Heartbeat.Enabled, "day_minutes": cfg.Heartbeat.FallbackDayMinutes, "night_minutes": cfg.Heartbeat.FallbackNightMinutes, "day_start": cfg.Heartbeat.DayStart, "day_end": cfg.Heartbeat.DayEnd, "quiet_start": cfg.Security.QuietStart, "quiet_end": cfg.Security.QuietEnd},
		"security":       map[string]any{"quiet_start": cfg.Security.QuietStart, "quiet_end": cfg.Security.QuietEnd},
		"health":         h.svc.Health(),
		"next_heartbeat": h.svc.nextHeartbeatInfo(),
		"channels":       map[string]any{"snowluma": h.svc.snowLumaStatus()},
		"workbench":      map[string]any{"dir": cfg.Workbench.Dir, "allow_shell": cfg.Workbench.AllowShell, "allow_network": cfg.Workbench.AllowNetwork, "auto_activity_minutes": cfg.Workbench.AutoActivityMinutes, "browser_url": cfg.Workbench.BrowserURL},
		"memory":         map[string]any{"dream_hour": cfg.Memory.DreamHour, "vault_dir": cfg.Memory.VaultDir},
	})
}

func (h *Handler) getConfig(c echo.Context) error {
	cfg := h.svc.Config().Redacted()
	return c.JSON(200, map[string]any{"config": cfg, "path": cfg.Path()})
}

func (h *Handler) putConfig(c echo.Context) error {
	var body struct {
		Name             *string        `json:"name"`
		Nickname         *string        `json:"nickname"`
		Style            *string        `json:"style"`
		Self             *string        `json:"self"`
		Boundaries       *string        `json:"boundaries"`
		Traits           map[string]int `json:"traits"`
		Model            *string        `json:"model"`
		Temperature      *float64       `json:"temperature"`
		DayMinutes       *int           `json:"day_minutes"`
		NightMinutes     *int           `json:"night_minutes"`
		Enabled          *bool          `json:"heartbeat_enabled"`
		SLEnabled        *bool          `json:"snowluma_enabled"`
		SLWS             *string        `json:"snowluma_ws"`
		SLToken          *string        `json:"snowluma_token"`
		SLAccount        *string        `json:"snowluma_account"`
		SLOwner          *string        `json:"snowluma_owner"`
		AllowShell       *bool          `json:"allow_shell"`
		AllowNetwork     *bool          `json:"allow_network"`
		AutoActivityMins *int           `json:"auto_activity_minutes"`
		DreamHour        *int           `json:"dream_hour"`
		DayStart         *string        `json:"day_start"`
		DayEnd           *string        `json:"day_end"`
		QuietStart       *string        `json:"quiet_start"`
		QuietEnd         *string        `json:"quiet_end"`
		GroupAtOnly      *bool          `json:"group_at_only"`
	}
	if err := c.Bind(&body); err != nil {
		return jsonErr(c, 400, "bad json", err)
	}
	err := h.svc.UpdateConfig(func(cfg *config.Config) {
		if body.Name != nil {
			cfg.Person.Name = *body.Name
		}
		if body.Nickname != nil {
			cfg.Person.Nickname = *body.Nickname
		}
		if body.Style != nil {
			cfg.Person.Style = *body.Style
		}
		if body.Self != nil {
			cfg.Person.Self = *body.Self
		}
		if body.Boundaries != nil {
			cfg.Person.Boundaries = *body.Boundaries
		}
		if body.Traits != nil {
			cfg.Person.Traits = body.Traits
		}
		if body.Model != nil {
			cfg.Brain.Model = *body.Model
		}
		if body.Temperature != nil {
			cfg.Brain.Temperature = *body.Temperature
		}
		if body.DayMinutes != nil {
			cfg.Heartbeat.FallbackDayMinutes = *body.DayMinutes
		}
		if body.NightMinutes != nil {
			cfg.Heartbeat.FallbackNightMinutes = *body.NightMinutes
		}
		if body.Enabled != nil {
			cfg.Heartbeat.Enabled = *body.Enabled
		}
		if body.SLEnabled != nil {
			cfg.Channels.SnowLuma.Enabled = *body.SLEnabled
		}
		if body.SLWS != nil {
			cfg.Channels.SnowLuma.WSURL = *body.SLWS
		}
		if body.SLToken != nil && *body.SLToken != "" && *body.SLToken != "***" {
			cfg.Channels.SnowLuma.Token = *body.SLToken
		}
		if body.SLAccount != nil {
			cfg.Channels.SnowLuma.AccountRef = *body.SLAccount
		}
		if body.SLOwner != nil {
			cfg.Channels.SnowLuma.OwnerExternalID = *body.SLOwner
		}
		if body.AllowShell != nil {
			cfg.Workbench.AllowShell = *body.AllowShell
		}
		if body.AllowNetwork != nil {
			cfg.Workbench.AllowNetwork = *body.AllowNetwork
		}
		if body.AutoActivityMins != nil {
			cfg.Workbench.AutoActivityMinutes = *body.AutoActivityMins
		}
		if body.DreamHour != nil {
			cfg.Memory.DreamHour = *body.DreamHour
		}
		if body.DayStart != nil {
			cfg.Heartbeat.DayStart = *body.DayStart
		}
		if body.DayEnd != nil {
			cfg.Heartbeat.DayEnd = *body.DayEnd
		}
		if body.QuietStart != nil {
			cfg.Security.QuietStart = *body.QuietStart
		}
		if body.QuietEnd != nil {
			cfg.Security.QuietEnd = *body.QuietEnd
		}
		if body.GroupAtOnly != nil {
			cfg.Channels.SnowLuma.GroupAtOnly = *body.GroupAtOnly
		}
	})
	if err != nil {
		return jsonErr(c, 400, "invalid config", err)
	}
	h.svc.stopSnowLuma()
	if h.svc.Config().Channels.SnowLuma.Enabled {
		h.svc.startSnowLuma()
	}
	h.svc.startChannels()
	return c.JSON(200, map[string]any{"ok": true, "config": h.svc.Config().Redacted()})
}

// ready is the orchestrator-facing probe. Core readiness means the storage is
// writable; a missing model or channel is a degraded capability, not a reason
// to fail the whole product.
func (h *Handler) ready(c echo.Context) error {
	health := h.svc.Health()
	storage, _ := health["storage"].(map[string]any)
	vaultOK, _ := storage["vault_ok"].(bool)
	model, _ := health["model"].(string)
	cfg := h.svc.Config()
	degraded := []string{}
	if model == "" {
		degraded = append(degraded, "model")
	}
	if !vaultOK {
		degraded = append(degraded, "storage")
	}
	channels := []string{}
	for name, conn := range cfg.Channels.Connections {
		if conn.Enabled {
			channels = append(channels, name)
			degraded = append(degraded, "channel:"+name)
		}
	}
	sort.Strings(channels)
	if cfg.Channels.SnowLuma.Enabled {
		channels = append(channels, "snowluma")
	}
	if os.Getenv("LITTLY_BRIDGE_TOKEN") == "" {
		degraded = append(degraded, "wechat_bridge")
	}
	state := h.svc.Store().Snapshot()
	ready := vaultOK
	return c.JSON(http.StatusOK, map[string]any{
		"ready": ready,
		"core": map[string]any{
			"storage_ok": vaultOK, "heartbeat_running": health["heartbeat_running"],
			"state_schema": state.Schema, "build": BuildInfo(),
		},
		"optional": map[string]any{
			"model": model != "", "voice": os.Getenv("VOICE_TOKEN_SECRET") != "",
			"wechat_bridge": os.Getenv("LITTLY_BRIDGE_TOKEN") != "", "channels": channels,
		},
		"degraded": degraded,
	})
}

func (h *Handler) today(c echo.Context) error {
	return c.JSON(200, h.todayPayload())
}

// todayPayload is the one answer to "what is she doing right now". Both the
// native route and the console contract read it, so the two front doors cannot
// drift into different versions of her day.
// activeGoalViews exposes only what a reader needs to understand what she is
// working on: no private rationale, just the goal, its next step and evidence
// count.
func activeGoalViews(st store.State) []map[string]any {
	out := []map[string]any{}
	for _, g := range tactiveGoals(&st, 5) {
		out = append(out, map[string]any{
			"id": g.ID, "title": g.Title, "status": g.Status, "progress": g.Progress,
			"next_step": g.NextStep, "evidence_count": len(g.EvidenceArtifactIDs),
			"evidence_ids": g.EvidenceArtifactIDs,
			"updated_at":   g.UpdatedAt,
		})
	}
	return out
}

func (h *Handler) todayPayload() map[string]any {
	st := h.svc.Store().Snapshot()
	p := h.svc.Person()
	var activities []store.Activity
	for i := len(st.Activities) - 1; i >= 0 && len(activities) < 8; i-- {
		activities = append(activities, st.Activities[i])
	}
	var events []store.Event
	for i := len(st.Events) - 1; i >= 0 && len(events) < 20; i-- {
		events = append(events, st.Events[i])
	}
	var runs []store.HeartbeatRun
	for i := len(st.HeartbeatRuns) - 1; i >= 0 && len(runs) < 5; i-- {
		runs = append(runs, st.HeartbeatRuns[i])
	}
	msgs := h.svc.recentMessages("owner", 12)
	// Artifacts the visible activities and goals actually point at. Only these
	// are returned: the page should open real products, not advertise files it
	// cannot resolve.
	byID := map[string]store.Artifact{}
	for _, a := range st.Artifacts {
		byID[a.ID] = a
	}
	seen := map[string]bool{}
	artifacts := []store.Artifact{}
	add := func(ids []string) {
		for _, id := range ids {
			if seen[id] {
				continue
			}
			if art, ok := byID[id]; ok {
				seen[id] = true
				artifacts = append(artifacts, art)
			}
		}
	}
	for _, a := range activities {
		add(a.ArtifactIDs)
	}
	for _, g := range st.Goals {
		if g.Status == "" || g.Status == "active" {
			add(g.EvidenceArtifactIDs)
		}
	}
	return map[string]any{
		"person": p, "runtime": st.Runtime, "health": h.svc.Health(), "next_heartbeat": h.svc.nextHeartbeatInfo(),
		"activities": activities, "goals": activeGoalViews(st), "artifacts": artifacts,
		"events": events, "heartbeat_runs": runs, "messages": msgs,
		"counts":           map[string]int{"memories": len(st.Memories), "people": len(st.People), "artifacts": len(st.Artifacts)},
		"approvals":        h.svc.ListApprovals(),
		"approval_history": recentApprovalResults(st.Approvals, 10),
	}
}

// Include executing and resolved approvals after refresh, even if the browser
// lost the response. Pending items retain their separate decision controls.
func recentApprovalResults(approvals []store.Approval, limit int) []store.Approval {
	out := []store.Approval{}
	for i := len(approvals) - 1; i >= 0 && len(out) < limit; i-- {
		if approvals[i].Status != "pending" {
			out = append(out, approvals[i])
		}
	}
	return out
}

func (h *Handler) messages(c echo.Context) error {
	limit := 50
	return c.JSON(200, map[string]any{"messages": h.svc.recentMessages("owner", limit)})
}

func (h *Handler) chat(c echo.Context) error {
	var body struct {
		Content string `json:"content"`
		// ClientTimezone is the browser's own IANA zone. It is used only for
		// rendering the human timeline. It is never inferred from the IP
		// address, the language or the data centre.
		ClientTimezone string `json:"client_timezone,omitempty"`
		// Images are data URLs attached to this message. They are shaped so a
		// non-vision model fails loudly at the provider rather than silently
		// receiving a message with a picture missing.
		Images []string `json:"images,omitempty"`
	}
	if err := c.Bind(&body); err != nil {
		return jsonErr(c, 400, "bad json", err)
	}
	images, err := normalizeChatImages(body.Images)
	if err != nil {
		return jsonErr(c, 400, "bad image", err)
	}
	opts := chatOptionsFrom(store.MessageOriginHuman)
	opts.ClientZone = strings.TrimSpace(body.ClientTimezone)
	opts.Images = images
	res, err := h.svc.HandleChatWithOptions(c.Request().Context(), body.Content, opts)
	if err != nil {
		return jsonErr(c, 500, "chat failed", err)
	}
	return c.JSON(200, res)
}

func (h *Handler) testModel(c echo.Context) error {
	ctx, cancel := context.WithTimeout(c.Request().Context(), 30*time.Second)
	defer cancel()
	res, err := h.svc.PingModel(ctx)
	if err != nil {
		return jsonErr(c, 502, "model test failed", err)
	}
	return c.JSON(200, res)
}

func (h *Handler) memories(c echo.Context) error {
	q := c.QueryParam("q")
	domain := c.QueryParam("domain")
	viewer := "owner"
	st := h.svc.Store().Snapshot()
	out := make([]store.Memory, 0)
	for _, m := range st.Memories {
		if m.Visibility == "private" {
			continue
		}
		if m.Visibility == "relationship" && m.VisibilityPeopleID != viewer {
			continue
		}
		if domain != "" && m.Domain != domain {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(m.Title+" "+m.Body), strings.ToLower(q)) {
			continue
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].EventTime.After(out[j].EventTime) })
	if len(out) > 100 {
		out = out[:100]
	}
	return c.JSON(200, map[string]any{"memories": out})
}

func (h *Handler) diaries(c echo.Context) error {
	return c.JSON(200, map[string]any{"diaries": h.svc.diaries(0)})
}

func (h *Handler) whispers(c echo.Context) error {
	limit, _ := strconv.Atoi(c.QueryParam("limit"))
	before, _ := strconv.Atoi(c.QueryParam("before"))
	page, err := h.svc.whisperPage(limit, before, c.QueryParam("q"))
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError).SetInternal(err)
	}
	return c.JSON(http.StatusOK, page)
}

func (h *Handler) whisperDelete(c echo.Context) error {
	id := c.Param("id")
	if id == "" {
		return echo.NewHTTPError(http.StatusNotFound, "whisper not found")
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if c.Request().ContentLength > 0 {
		_ = c.Bind(&body)
	}
	reason := strings.TrimSpace(body.Reason)
	if reason == "" {
		reason = "owner_deleted"
	}
	if err := h.svc.DeleteWhisper(id, reason); err != nil {
		if errors.Is(err, ErrWhisperNotFound) {
			return echo.NewHTTPError(http.StatusNotFound, "whisper not found")
		}
		return echo.NewHTTPError(http.StatusInternalServerError).SetInternal(err)
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) diary(c echo.Context) error {
	view, ok := h.svc.diary(c.Param("id"))
	if !ok {
		return echo.NewHTTPError(http.StatusNotFound, "diary not found")
	}
	return c.JSON(200, map[string]any{"diary": view})
}

func (h *Handler) diaryWrite(c echo.Context) error {
	already, err := h.svc.writeDiary(c.Request().Context())
	if err == errNoModel {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "model is not configured")
	}
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError).SetInternal(err)
	}
	return c.JSON(200, map[string]any{"alreadyWritten": already})
}

func (h *Handler) diaryDelete(c echo.Context) error {
	ok, err := h.svc.deleteDiary(c.Param("id"))
	if err != nil {
		return err
	}
	if !ok {
		return echo.NewHTTPError(http.StatusNotFound, "diary not found")
	}
	return c.JSON(200, map[string]any{"ok": true})
}

func (h *Handler) people(c echo.Context) error {
	st := h.svc.Store().Snapshot()
	includeArchived := c.QueryParam("archived") == "1"
	out := make([]map[string]any, 0)
	for _, p := range st.People {
		if p.Tier == "archived" && !includeArchived {
			continue
		}
		out = append(out, map[string]any{
			"id": p.ID, "name": p.DisplayName, "tier": p.Tier, "relationship": p.Relationship,
			"closeness": p.Closeness, "important": p.Important, "brief": p.Brief, "channel": p.Channel,
			"last": p.LastInteractionAt, "card_mode": p.CardMode, "interactions": p.InteractionCount,
			"archived_at": p.ArchivedAt,
		})
	}
	return c.JSON(200, map[string]any{"people": out})
}

func (h *Handler) peopleCreate(c echo.Context) error {
	var body struct {
		Name       string `json:"name"`
		Channel    string `json:"channel"`
		ExternalID string `json:"external_id"`
	}
	if err := c.Bind(&body); err != nil {
		return jsonErr(c, 400, "bad json", err)
	}
	if strings.TrimSpace(body.Name) == "" {
		return c.JSON(400, map[string]string{"error": "name required"})
	}
	channel := strings.TrimSpace(body.Channel)
	if channel == "" {
		channel = "manual"
	}
	ext := strings.TrimSpace(body.ExternalID)
	if ext == "" {
		ext = "manual:" + store.NewID("p")
	}
	p, err := h.svc.EnsureContact(channel, ext, body.Name)
	if err != nil {
		return jsonErr(c, 400, "create person failed", err)
	}
	return c.JSON(200, map[string]any{"person": p})
}

func (h *Handler) memoriesCreate(c echo.Context) error {
	var body struct {
		Title      string `json:"title"`
		Body       string `json:"body"`
		Domain     string `json:"domain"`
		Importance int    `json:"importance"`
		Visibility string `json:"visibility"`
	}
	if err := c.Bind(&body); err != nil {
		return jsonErr(c, 400, "bad json", err)
	}
	if strings.TrimSpace(body.Title) == "" || strings.TrimSpace(body.Body) == "" {
		return c.JSON(400, map[string]string{"error": "title and body required"})
	}
	if body.Visibility == "" {
		body.Visibility = "public"
	}
	receipt, err := h.svc.SubmitMemory(c.Request().Context(), MemoryCommand{
		Intent: IntentImport, Title: body.Title, Body: body.Body,
		Domain: body.Domain, Kind: "episodic", Assertion: "user_statement",
		Importance: body.Importance, Visibility: body.Visibility,
		EventTime: nowUTC(), EventTimeKnown: true, TimePrecision: store.PrecisionMinute,
		RequestKey: "console:create:" + body.Title + ":" + body.Body, Origin: "owner",
	})
	if err != nil {
		return jsonErr(c, 400, "create memory failed", err)
	}
	if receipt.MemoryID == "" {
		return jsonErr(c, 400, "create memory failed", fmt.Errorf("%s", receipt.ReasonCode))
	}
	for _, m := range h.svc.st.Snapshot().Memories {
		if m.ID == receipt.MemoryID {
			return c.JSON(200, map[string]any{"memory": m, "receipt": receipt})
		}
	}
	return jsonErr(c, 400, "create memory failed", fmt.Errorf("memory not found"))
}

func (h *Handler) person(c echo.Context) error {
	p, card := h.svc.PersonCard(c.Param("id"))
	if p.ID == "" {
		return c.JSON(404, map[string]string{"error": "not found"})
	}
	return c.JSON(200, map[string]any{"person": p, "card": card})
}

func (h *Handler) personImportant(c echo.Context) error {
	var body struct {
		Important bool `json:"important"`
	}
	_ = c.Bind(&body)
	if err := h.svc.SetImportant(c.Param("id"), body.Important); err != nil {
		return jsonErr(c, 400, "update failed", err)
	}
	return c.JSON(200, map[string]any{"ok": true})
}

func (h *Handler) personTier(c echo.Context) error {
	var body struct {
		Tier string `json:"tier"`
	}
	if err := c.Bind(&body); err != nil {
		return jsonErr(c, 400, "bad json", err)
	}
	p, err := h.svc.SetTier(c.Param("id"), body.Tier)
	if err != nil {
		return jsonErr(c, 400, "set tier failed", err)
	}
	return c.JSON(200, map[string]any{"ok": true, "person": p})
}

func (h *Handler) personArchive(c echo.Context) error {
	if err := h.svc.Archive(c.Param("id"), "manual"); err != nil {
		return jsonErr(c, 400, "archive failed", err)
	}
	return c.JSON(200, map[string]any{"ok": true})
}

func (h *Handler) archive(c echo.Context) error {
	q := c.QueryParam("q")
	return c.JSON(200, map[string]any{"candidates": h.svc.Recall(q, 10)})
}

func (h *Handler) archiveRestore(c echo.Context) error {
	p, err := h.svc.Restore(c.Param("id"))
	if err != nil {
		return jsonErr(c, 400, "restore failed", err)
	}
	return c.JSON(200, map[string]any{"ok": true, "person": p})
}

func (h *Handler) activityRun(c echo.Context) error {
	a, err := h.svc.RunSoloActivity(c.Request().Context())
	if err != nil {
		return jsonErr(c, 500, "activity failed", err)
	}
	return c.JSON(200, map[string]any{"activity": a})
}

func (h *Handler) activities(c echo.Context) error {
	st := h.svc.Store().Snapshot()
	return c.JSON(200, map[string]any{"activities": st.Activities})
}

func (h *Handler) artifacts(c echo.Context) error {
	st := h.svc.Store().Snapshot()
	var out []store.Artifact
	for i := len(st.Artifacts) - 1; i >= 0 && len(out) < 100; i-- {
		out = append(out, st.Artifacts[i])
	}
	return c.JSON(200, map[string]any{"artifacts": out})
}

func (h *Handler) files(c echo.Context) error {
	rel := c.QueryParam("path")
	res, err := h.svc.toolFileList(rel)
	if err != nil {
		return jsonErr(c, 400, "list failed", err)
	}
	return c.Blob(200, "application/json", []byte(res))
}

func (h *Handler) fileContent(c echo.Context) error {
	rel := c.QueryParam("path")
	if rel == "" {
		return c.JSON(400, map[string]string{"error": "path required"})
	}
	res, err := h.svc.toolFileRead(rel)
	if err != nil {
		return jsonErr(c, 404, "read failed", err)
	}
	return c.JSON(200, map[string]any{"path": rel, "content": res})
}

func (h *Handler) fileRaw(c echo.Context) error {
	rel := c.QueryParam("path")
	if rel == "" {
		return c.JSON(400, map[string]string{"error": "path required"})
	}
	if h.svc.computer != nil {
		data, err := h.svc.computer.Read(c.Request().Context(), rel, h.svc.Config().Workbench.MaxFileBytes)
		if err != nil {
			return jsonErr(c, 404, "read failed", err)
		}
		return c.Blob(200, mimeOf(rel), data)
	}
	full, err := h.svc.workspacePath(rel)
	if err != nil {
		return jsonErr(c, 400, "bad path", err)
	}
	if info, err := os.Stat(full); err != nil || info.IsDir() {
		return c.JSON(404, map[string]string{"error": "not found"})
	}
	return c.File(full)
}

func (h *Handler) fileWrite(c echo.Context) error {
	var body struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := c.Bind(&body); err != nil {
		return jsonErr(c, 400, "bad json", err)
	}
	res, err := h.svc.toolFileWrite(body.Path, body.Content)
	if err != nil {
		return jsonErr(c, 400, "write failed", err)
	}
	return c.Blob(200, "application/json", []byte(res))
}

func (h *Handler) terminal(c echo.Context) error {
	var body struct {
		Command string `json:"command"`
	}
	if err := c.Bind(&body); err != nil {
		return jsonErr(c, 400, "bad json", err)
	}
	out, err := h.svc.RunTerminalCommand(c.Request().Context(), body.Command)
	if err != nil {
		return jsonErr(c, 400, "terminal failed", err)
	}
	return c.JSON(200, map[string]any{"output": out})
}

func (h *Handler) approvals(c echo.Context) error {
	return c.JSON(200, map[string]any{"approvals": h.svc.ListApprovals()})
}

func (h *Handler) approve(c echo.Context) error {
	a, err := h.svc.ResolveApproval(c.Request().Context(), c.Param("id"), true)
	if err != nil {
		return jsonErr(c, 400, "approve failed", err)
	}
	return c.JSON(200, map[string]any{"approval": a})
}

func (h *Handler) deny(c echo.Context) error {
	a, err := h.svc.ResolveApproval(c.Request().Context(), c.Param("id"), false)
	if err != nil {
		return jsonErr(c, 400, "deny failed", err)
	}
	return c.JSON(200, map[string]any{"approval": a})
}

func (h *Handler) snapshots(c echo.Context) error {
	list, err := h.svc.ListSnapshots()
	if err != nil {
		return jsonErr(c, 500, "list snapshots failed", err)
	}
	return c.JSON(200, map[string]any{"snapshots": list})
}

func (h *Handler) snapshotCreate(c echo.Context) error {
	info, err := h.svc.CreateSnapshot()
	if err != nil {
		return jsonErr(c, 500, "snapshot failed", err)
	}
	return c.JSON(200, info)
}

func (h *Handler) snapshotRestore(c echo.Context) error {
	n, err := h.svc.RestoreSnapshot(c.Param("id"))
	if err != nil {
		return jsonErr(c, 400, "restore failed", err)
	}
	return c.JSON(200, map[string]any{"ok": true, "files": n})
}

func (h *Handler) browser(c echo.Context) error {
	var body struct {
		URL        string `json:"url"`
		Screenshot bool   `json:"screenshot"`
	}
	if err := c.Bind(&body); err != nil {
		return jsonErr(c, 400, "bad json", err)
	}
	out, err := h.svc.Browse(c.Request().Context(), body.URL, body.Screenshot)
	if err != nil {
		return jsonErr(c, 502, "browser failed", err)
	}
	return c.JSON(200, out)
}

func (h *Handler) browserCookies(c echo.Context) error {
	var body struct {
		Cookies []BrowserCookie `json:"cookies"`
		Header  string          `json:"header"`
		Domain  string          `json:"domain"`
	}
	if err := c.Bind(&body); err != nil {
		return jsonErr(c, 400, "bad json", err)
	}
	cookies := body.Cookies
	if body.Header != "" {
		domain := body.Domain
		if domain == "" {
			domain = ".bilibili.com"
		}
		cookies = append(cookies, ParseCookieHeader(domain, body.Header)...)
	}
	n, err := h.svc.SetBrowserCookies(c.Request().Context(), cookies)
	if err != nil {
		return jsonErr(c, 502, "set cookies failed", err)
	}
	return c.JSON(200, map[string]any{"ok": true, "set": n})
}

func (h *Handler) browserEval(c echo.Context) error {
	var body struct {
		URL    string `json:"url"`
		Script string `json:"script"`
	}
	if err := c.Bind(&body); err != nil {
		return jsonErr(c, 400, "bad json", err)
	}
	out, err := h.svc.BrowserEval(c.Request().Context(), body.URL, body.Script, false)
	if err != nil {
		return jsonErr(c, 502, "browser eval failed", err)
	}
	return c.JSON(200, out)
}

func (h *Handler) browserStatus(c echo.Context) error {
	return c.JSON(200, h.svc.BrowserStatus(c.Request().Context()))
}

func (h *Handler) events(c echo.Context) error {
	st := h.svc.Store().Snapshot()
	var out []store.Event
	for i := len(st.Events) - 1; i >= 0 && len(out) < 200; i-- {
		out = append(out, st.Events[i])
	}
	return c.JSON(200, map[string]any{"events": out})
}

func (h *Handler) heartbeatInfo(c echo.Context) error {
	st := h.svc.Store().Snapshot()
	var runs []store.HeartbeatRun
	for i := len(st.HeartbeatRuns) - 1; i >= 0 && len(runs) < 20; i-- {
		runs = append(runs, st.HeartbeatRuns[i])
	}
	var hbs []store.Heartbeat
	for i := len(st.Heartbeats) - 1; i >= 0 && len(hbs) < 20; i-- {
		hbs = append(hbs, st.Heartbeats[i])
	}
	return c.JSON(200, map[string]any{"next": h.svc.nextHeartbeatInfo(), "runs": runs, "heartbeats": hbs})
}

func (h *Handler) heartbeatControl(c echo.Context) error {
	var body struct {
		Action  string `json:"action"`
		Minutes int    `json:"minutes"`
		Reason  string `json:"reason"`
	}
	if err := c.Bind(&body); err != nil {
		return jsonErr(c, 400, "bad json", err)
	}
	switch body.Action {
	case "now":
		h.svc.runHeartbeat("manual", "手动心跳")
	case "pause":
		h.svc.mu.Lock()
		h.svc.paused = true
		h.svc.mu.Unlock()
	case "resume":
		h.svc.mu.Lock()
		h.svc.paused = false
		h.svc.fallbackAt = time.Now()
		h.svc.mu.Unlock()
		// Resuming is an explicit user action; clear the no-op streak so the
		// governor does not immediately re-pause the next fallback heartbeat.
		_ = h.svc.st.Mutate(func(st *store.State) error { st.Runtime.NoopStreak = 0; return nil })
	case "schedule":
		if err := h.svc.scheduleSelfHeartbeat(time.Duration(body.Minutes)*time.Minute, body.Reason); err != nil {
			return jsonErr(c, 400, "schedule failed", err)
		}
	default:
		return c.JSON(400, map[string]string{"error": "unknown action"})
	}
	return c.JSON(200, map[string]any{"ok": true, "next": h.svc.nextHeartbeatInfo()})
}

func (h *Handler) dream(c echo.Context) error {
	d, err := h.svc.RunDream(c.Request().Context())
	if err != nil {
		return jsonErr(c, 500, "dream failed", err)
	}
	return c.JSON(200, map[string]any{"dream": d})
}

func (h *Handler) callTurn(c echo.Context) error {
	var input CallTurnInput
	if err := c.Bind(&input); err != nil {
		return jsonErr(c, 400, "bad call turn", err)
	}
	result, err := h.svc.HandleCallTurn(c.Request().Context(), input)
	if err != nil {
		return jsonErr(c, 502, "call turn failed", err)
	}
	return c.JSON(200, result)
}

func (h *Handler) callToken(c echo.Context) error {
	var input struct {
		CallID string `json:"call_id"`
	}
	if c.Request().ContentLength > 0 {
		if err := c.Bind(&input); err != nil {
			return jsonErr(c, 400, "bad call token request", err)
		}
	}
	if input.CallID != "" {
		token, ttl, err := h.svc.SignPendingCallToken(input.CallID)
		if err != nil {
			return jsonErr(c, 400, "pending call unavailable", err)
		}
		return c.JSON(200, map[string]any{"token": token, "expiresInMs": ttl})
	}
	token, ttl := h.svc.SignCallToken()
	if token == "" {
		return c.JSON(503, map[string]string{"error": "voice_token_secret_not_configured"})
	}
	return c.JSON(200, map[string]any{"token": token, "expiresInMs": ttl})
}

func (h *Handler) callEnded(c echo.Context) error {
	var body struct {
		DurationSec int      `json:"duration_sec"`
		CallID      string   `json:"call_id"`
		Transcript  []string `json:"transcript"`
	}
	if err := c.Bind(&body); err != nil {
		return jsonErr(c, 400, "bad json", err)
	}
	if err := h.svc.OnCallEndedFor(c.Request().Context(), body.CallID, body.DurationSec, body.Transcript); err != nil {
		return jsonErr(c, 500, "call end failed", err)
	}
	return c.JSON(200, map[string]any{"ok": true})
}

func (h *Handler) channelInbound(c echo.Context) error {
	var body struct {
		Channel         string `json:"channel"`
		ExternalID      string `json:"external_id"`
		OwnerExternalID string `json:"owner_external_id"`
		Name            string `json:"name"`
		Text            string `json:"text"`
	}
	if err := c.Bind(&body); err != nil {
		return jsonErr(c, 400, "bad json", err)
	}
	if strings.TrimSpace(body.Text) == "" || strings.TrimSpace(body.ExternalID) == "" {
		return c.JSON(400, map[string]string{"error": "external_id and text required"})
	}
	if body.Channel == "" {
		body.Channel = "wechat"
	}
	if handled, err := h.svc.ConsumeBinding(c.Request().Context(), body.Channel, body.ExternalID, body.Text); err != nil {
		return jsonErr(c, 400, "binding failed", err)
	} else if handled {
		return c.JSON(200, map[string]any{"replied": true, "reply": "绑定好了。", "action": "binding"})
	}
	var p store.Person
	var err error
	if body.Channel == "wechat" && body.OwnerExternalID != "" && body.ExternalID == body.OwnerExternalID && secureEqual(c.Request().Header.Get("X-Littly-Bridge-Token"), os.Getenv("LITTLY_BRIDGE_TOKEN")) {
		p = h.svc.Person()
		err = h.svc.st.Mutate(func(st *store.State) error {
			if st.Meta == nil {
				st.Meta = map[string]any{}
			}
			st.Meta["wechat_owner_external_id"] = body.OwnerExternalID
			return nil
		})
	} else {
		p, err = h.svc.ResolveChannelPerson(body.Channel, body.ExternalID, body.Name)
	}
	if err != nil {
		return jsonErr(c, 400, "contact failed", err)
	}
	res, err := h.svc.HandleChannelChat(c.Request().Context(), p, body.Channel+":"+body.ExternalID, body.Channel, body.Text)
	if err != nil {
		return jsonErr(c, 500, "chat failed", err)
	}
	return c.JSON(200, map[string]any{"replied": res.Replied, "reply": res.Reply, "action": res.Action, "reason": res.Reason})
}

func (h *Handler) connections(c echo.Context) error {
	cfg := h.svc.Config().Redacted()
	statuses := h.svc.channelStatuses()
	out := make([]map[string]any, 0, len(statuses))
	for _, st := range statuses {
		conf := cfg.Channels.Connections[st.Type]
		out = append(out, map[string]any{
			"type": st.Type, "enabled": conf.Enabled, "connected": st.Connected,
			"credentials": conf.Credentials, "last_error": st.LastError, "last_event": st.LastEvent,
		})
	}
	return c.JSON(200, map[string]any{"connections": out})
}

func (h *Handler) connectionUpdate(c echo.Context) error {
	typ := c.Param("type")
	var body struct {
		Enabled     bool           `json:"enabled"`
		Credentials map[string]any `json:"credentials"`
	}
	if err := c.Bind(&body); err != nil {
		return jsonErr(c, 400, "bad json", err)
	}
	if err := h.svc.updateChannelConfig(typ, body.Enabled, body.Credentials); err != nil {
		return jsonErr(c, 400, "update channel failed", err)
	}
	return c.JSON(200, map[string]any{"ok": true, "statuses": h.svc.channelStatuses()})
}

func (h *Handler) world(c echo.Context) error {
	cfg := h.svc.Config().Redacted()
	return c.JSON(200, map[string]any{
		"channels":  map[string]any{"snowluma": h.svc.snowLumaStatus()},
		"workbench": map[string]any{"dir": cfg.Workbench.Dir, "allow_shell": cfg.Workbench.AllowShell, "allow_network": cfg.Workbench.AllowNetwork, "auto_activity_minutes": cfg.Workbench.AutoActivityMinutes, "browser_url": cfg.Workbench.BrowserURL},
		"memory":    map[string]any{"dream_hour": cfg.Memory.DreamHour, "vault_dir": cfg.Memory.VaultDir},
		"owner":     h.svc.Person(),
		"model":     cfg.Brain.Model,
		"dirs":      map[string]string{"vault": cfg.Memory.VaultDir, "workspace": cfg.Workbench.Dir},
	})
}

func jsonErr(c echo.Context, code int, msg string, err error) error {
	return c.JSON(code, map[string]any{"error": msg, "detail": err.Error()})
}

// BrokenHandler is registered when the Littly service cannot initialize. It
// keeps the server booting while making the failure visible instead of a 404.
type BrokenHandler struct{ Err error }

func NewBrokenHandler(err error) *BrokenHandler { return &BrokenHandler{Err: err} }

func (h *BrokenHandler) Register(e *echo.Echo) {
	e.GET("/littly/*", func(c echo.Context) error {
		return c.JSON(503, map[string]any{"error": "littly unavailable", "detail": h.Err.Error()})
	})
}

// chatImageLimit bounds one message's attachments. A handful is a conversation;
// a hundred is a file transfer.
const chatImageLimit = 4

// chatImageBytes bounds a single attachment after base64 decoding.
const chatImageBytes = 6 << 20

// normalizeChatImages validates the data URLs a chat request attached.
//
// Only inline data URLs are accepted: fetching a remote URL here would let the
// client make the server reach arbitrary hosts, and a plain path would let it
// read the filesystem.
func normalizeChatImages(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > chatImageLimit {
		return nil, fmt.Errorf("最多 %d 张图片", chatImageLimit)
	}
	out := make([]string, 0, len(raw))
	for _, value := range raw {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if !strings.HasPrefix(value, "data:image/") {
			return nil, fmt.Errorf("只接受内嵌图片数据（data:image/...）")
		}
		comma := strings.IndexByte(value, ',')
		if comma < 0 || !strings.Contains(value[:comma], ";base64") {
			return nil, fmt.Errorf("图片数据必须是 base64 编码")
		}
		decoded := base64.StdEncoding.DecodedLen(len(value) - comma - 1)
		if decoded > chatImageBytes {
			return nil, fmt.Errorf("图片超过大小上限")
		}
		out = append(out, value)
	}
	return out, nil
}
