package app

import (
	"net/http"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func (h *Handler) onboardingRoute(c echo.Context) error {
	path := "onboarding"
	if action := c.Param("action"); action != "" {
		path += "/" + action
	}
	return h.onboardingHTTP(c, path, false)
}

// Native and legacy callers use one persisted completion flag. A local browser
// cache cannot complete setup; completion is acknowledged only after commit.
func (h *Handler) onboardingHTTP(c echo.Context, path string, compat bool) error {
	respond := func(value any) error {
		if compat {
			return consoleOK(c, value)
		}
		return c.JSON(200, value)
	}
	method := c.Request().Method
	if path == "onboarding" && method == http.MethodGet {
		st := h.svc.st.Snapshot()
		d, err := readConsole(&st)
		if err != nil {
			return consoleInternal(err)
		}
		cfg := h.svc.Config()
		return respond(map[string]any{"completed": d.Onboarded, "steps": map[string]bool{"model": h.svc.LLM() != nil, "persona": cfg.Person.Self != "", "wechat": false}})
	}
	if (path == "onboarding/complete" || path == "onboarding/reset") && method == http.MethodPost {
		complete := path == "onboarding/complete"
		if complete && h.svc.LLM() == nil {
			return echo.NewHTTPError(http.StatusConflict, "configure a model before completing setup")
		}
		if err := h.mutateConsole(func(d *consoleState, _ *store.State) error { d.Onboarded = complete; return nil }); err != nil {
			return consoleInternal(err)
		}
		return respond(map[string]any{"ok": true, "completed": complete})
	}
	if path == "onboarding/test-model" && method == http.MethodPost {
		var body struct {
			BaseURL string `json:"baseUrl"`
			APIKey  string `json:"apiKey"`
			Model   string `json:"model"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		cfg := h.svc.Config().Brain
		if strings.TrimSpace(body.BaseURL) != "" {
			cfg.BaseURL = body.BaseURL
		}
		if body.APIKey != "" {
			cfg.APIKey = body.APIKey
		}
		if strings.TrimSpace(body.Model) != "" {
			cfg.Model = body.Model
		}
		client, err := llm.New(cfg)
		if err != nil {
			return c.JSON(http.StatusBadRequest, map[string]any{"ok": false, "error": "model configuration is incomplete or invalid"})
		}
		started := time.Now()
		_, err = client.Chat(c.Request().Context(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "Reply ok"}}, MaxTokens: 8})
		if err != nil {
			return c.JSON(http.StatusBadGateway, map[string]any{"ok": false, "error": "model connection test failed; check endpoint, model and credentials"})
		}
		return respond(map[string]any{"ok": true, "model": client.Model(), "latencyMs": time.Since(started).Milliseconds()})
	}
	return echo.NewHTTPError(http.StatusMethodNotAllowed)
}
