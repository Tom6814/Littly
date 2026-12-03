package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func (h *Handler) consoleBot() map[string]any {
	st := h.svc.st.Snapshot()
	d, _ := readConsole(&st)
	cfg := h.svc.Config()
	settings := map[string]any{}
	for k, v := range d.Settings {
		settings[k] = v
	}
	voice := map[string]any{}
	if raw, ok := st.Meta["voice.runtime"]; ok {
		b, _ := json.Marshal(raw)
		_ = json.Unmarshal(b, &voice)
	}
	settings["voice"] = map[string]any{"enabled": voice["enabled"], "model": voice["model"], "referenceId": voice["reference_id"], "speed": voice["speed"], "temperature": voice["temperature"], "apiKeySet": consoleSecretSet(voice["fish_api_key"]), "deepgramApiKeySet": consoleSecretSet(voice["deepgram_api_key"])}
	settings["proactive"] = proactiveView(cfg)
	return map[string]any{"id": "owner", "name": cfg.Person.Name, "characterId": "owner", "createdAt": h.svc.Person().CreatedAt, "settings": settings}
}
func consoleSecretSet(v any) bool { text, ok := v.(string); return ok && text != "" }

func consoleHour(s string) int {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0
	}
	return t.Hour()
}
func (h *Handler) consoleSettings(c echo.Context, path string) error {
	method := c.Request().Method
	if path == "bots" && method == "GET" {
		return consoleOK(c, map[string]any{"bots": []any{h.consoleBot()}})
	}
	if strings.HasPrefix(path, "bots/") {
		parts := strings.Split(path, "/")
		if len(parts) < 2 || parts[1] != "owner" {
			return consoleError(404)
		}
		if len(parts) == 3 && parts[2] == "channels" {
			return h.consoleChannels(c)
		}
		if len(parts) != 2 {
			return consoleError(501)
		}
		if method == "GET" {
			return consoleOK(c, map[string]any{"bot": h.consoleBot()})
		}
		if method != "PATCH" && method != "PUT" {
			return consoleError(405)
		}
		var body map[string]any
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		if settings, ok := body["settings"].(map[string]any); ok {
			delete(body, "settings")
			for k, v := range settings {
				body[k] = v
			}
		}
		// Voice and legacy model groups must not appear saved when the runtime only
		// consumes bridge environment configuration.
		for key := range body {
			if key != "name" && key != "proactive" && key != "voice" {
				return consoleError(501)
			}
		}
		var proactive *proactivePatch
		if value, exists := body["proactive"]; exists {
			raw, err := json.Marshal(value)
			if err != nil {
				return consoleError(400)
			}
			patch, err := decodeProactivePatch(raw)
			if err != nil {
				return echo.NewHTTPError(400, err.Error())
			}
			proactive = &patch
		}

		if voice, ok := body["voice"].(map[string]any); ok {
			fields := map[string]string{"enabled": "enabled", "model": "model", "referenceId": "reference_id", "speed": "speed", "temperature": "temperature", "apiKey": "fish_api_key", "deepgramApiKey": "deepgram_api_key"}
			for key, value := range voice {
				if _, ok := fields[key]; !ok {
					return consoleError(400)
				}
				if key == "speed" {
					n, ok := value.(float64)
					if !ok || n < 0.5 || n > 2 {
						return consoleError(400)
					}
				}
				if key == "temperature" {
					n, ok := value.(float64)
					if !ok || n < 0 || n > 1 {
						return consoleError(400)
					}
				}
			}
			if err := h.mutateConsole(func(_ *consoleState, st *store.State) error {
				runtime := map[string]any{}
				if raw, ok := st.Meta["voice.runtime"]; ok {
					b, _ := json.Marshal(raw)
					if err := json.Unmarshal(b, &runtime); err != nil {
						return err
					}
				}
				for key, value := range voice {
					if key == "apiKey" || key == "deepgramApiKey" {
						text, ok := value.(string)
						if !ok {
							return consoleError(400)
						}
						if text == "" || strings.Trim(text, "*") == "" {
							continue
						}
					}
					runtime[fields[key]] = value
				}
				st.Meta["voice.runtime"] = runtime
				return nil
			}); err != nil {
				return consoleInternal(err)
			}
		}
		err := h.svc.UpdateConfig(func(cfg *config.Config) {
			if name, ok := body["name"].(string); ok {
				cfg.Person.Name = name
			}
			if proactive != nil {
				applyProactivePatch(cfg, *proactive)
			}
		})
		if err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"bot": h.consoleBot()})
	}
	if path == "settings/ai" {
		return h.modelSettingsHTTP(c, true)
	}

	if path == "persona-rules" {
		if method == "GET" {
			return consoleOK(c, h.svc.personaRules())
		}
		if method != "PUT" {
			return consoleError(405)
		}
		var body personaRulesInput
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		if err := h.svc.savePersonaRules(body); err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, h.svc.personaRules())
	}

	if path == "onboarding" || strings.HasPrefix(path, "onboarding/") {
		return h.onboardingHTTP(c, path, true)
	}

	if path == "settings/platform" && method == "GET" {
		return consoleOK(c, map[string]any{"registrationEnabled": false})
	}
	return consoleError(501)
}
func (h *Handler) consoleChannels(c echo.Context) error {
	if c.Request().Method == "GET" {
		cfg := h.svc.Config().Redacted()
		out := map[string]any{}
		for typ, conn := range cfg.Channels.Connections {
			v := map[string]any{"enabled": conn.Enabled}
			for k, x := range conn.Credentials {
				v[k] = x
			}
			out[typ] = v
		}
		return consoleOK(c, map[string]any{"channels": out})
	}
	if c.Request().Method != "PUT" && c.Request().Method != "PATCH" {
		return consoleError(405)
	}
	var body struct {
		Channels map[string]map[string]any `json:"channels"`
	}
	if err := consoleBody(c, &body); err != nil {
		return err
	}
	// The channel runtime owns credential validation and restart semantics.
	for typ := range body.Channels {
		if typ != "telegram" && typ != "discord" && typ != "feishu" && typ != "slack" && typ != "weixin" && typ != "wechat" {
			return consoleError(501)
		}
	}
	for typ, v := range body.Channels {
		enabled, _ := v["enabled"].(bool)
		delete(v, "enabled")
		if err := h.svc.updateChannelConfig(typ, enabled, v); err != nil {
			return consoleInternal(err)
		}
	}
	return consoleOK(c, map[string]any{"ok": true})
}

// embedding formats the settings page may choose.
//
// They are the embedding protocols the SDK supports, named the way Memoh names
// its client types so a value copied from a provider record works unchanged.
const (
	embeddingFormatOpenAI = "openai"
	embeddingFormatGoogle = "google-generative-ai"
)

// embeddingProviderForFormat maps a UI format onto the provider value the
// embedding SDK expects.
func embeddingProviderForFormat(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "openai", "openai-completions", "compatible":
		return embeddingFormatOpenAI, nil
	case "google", "gemini", "google-generative-ai":
		return embeddingFormatGoogle, nil
	default:
		return "", fmt.Errorf("unsupported embedding format %q", raw)
	}
}

// embeddingFormatLabel is the inverse, for reading back into the UI.
func embeddingFormatLabel(provider string) string {
	switch provider {
	case embeddingFormatGoogle:
		return "google"
	case embeddingFormatOpenAI, "":
		return "openai"
	default:
		return provider
	}
}

// defaultEmbeddingBaseURL is where each embedding protocol is reached when the
// operator left the endpoint empty.
func defaultEmbeddingBaseURL(provider string) string {
	switch provider {
	case embeddingFormatGoogle:
		return "https://generativelanguage.googleapis.com"
	default:
		return "https://api.openai.com/v1"
	}
}

// errKeyLooksLikeAddress names the mistake the two adjacent fields invite.
var errKeyLooksLikeAddress = fmt.Errorf("API Key 里填的是接口地址，密钥应该是一串令牌（通常以 sk- 开头）")

// looksLikeAddress reports whether a value is an endpoint rather than a key.
//
// The endpoint and the key sit next to each other in the form, and pasting the
// wrong one produces a 401 from the provider that says nothing about the cause.
// Catching it at save time is the only place the mistake is still obvious.
func looksLikeAddress(value string) bool {
	v := strings.ToLower(strings.TrimSpace(value))
	if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") {
		return true
	}
	// A bare host with a path, e.g. "newapi.example.com/v1".
	if !strings.Contains(v, "/") {
		return false
	}
	if strings.Contains(v, " ") {
		return false
	}
	return strings.Contains(v, ".com/") || strings.Contains(v, ".win/") ||
		strings.Contains(v, ".cn/") || strings.Contains(v, ".net/") ||
		strings.Contains(v, ".io/") || strings.Contains(v, ".ai/") ||
		strings.HasSuffix(v, "/v1")
}
