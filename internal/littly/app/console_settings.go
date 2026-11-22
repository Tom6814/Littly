package app

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/llm"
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
	settings["proactive"] = map[string]any{"enabled": cfg.Heartbeat.Enabled, "heartbeatEnabled": cfg.Heartbeat.Enabled, "quietStart": consoleHour(cfg.Security.QuietStart), "quietEnd": consoleHour(cfg.Security.QuietEnd), "dailyLimit": cfg.Heartbeat.MaxTurnsPerDay, "minInterval": cfg.Heartbeat.SpacingSeconds}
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
		if p, ok := body["proactive"].(map[string]any); ok {
			for key := range p {
				if key != "enabled" && key != "heartbeatEnabled" && key != "quietStart" && key != "quietEnd" && key != "dailyLimit" && key != "minInterval" {
					return consoleError(501)
				}
			}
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
			if p, ok := body["proactive"].(map[string]any); ok {
				if v, ok := p["enabled"].(bool); ok {
					cfg.Heartbeat.Enabled = v
				}
				if v, ok := p["heartbeatEnabled"].(bool); ok {
					cfg.Heartbeat.Enabled = v
				}
				if v, ok := p["dailyLimit"].(float64); ok {
					cfg.Heartbeat.MaxTurnsPerDay = int(v)
				}
				if v, ok := p["minInterval"].(float64); ok {
					cfg.Heartbeat.SpacingSeconds = int(v)
				}
				if v, ok := p["quietStart"].(float64); ok {
					cfg.Security.QuietStart = time.Date(2000, 1, 1, int(v), 0, 0, 0, time.UTC).Format("15:04")
				}
				if v, ok := p["quietEnd"].(float64); ok {
					cfg.Security.QuietEnd = time.Date(2000, 1, 1, int(v), 0, 0, 0, time.UTC).Format("15:04")
				}
			}
		})
		if err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"bot": h.consoleBot()})
	}
	if path == "settings/ai" {
		cfg := h.svc.Config()
		if method == "GET" {
			format, _ := llm.NormalizeFormat(cfg.Brain.Format)
			return consoleOK(c, map[string]any{
				"format": format, "formats": llm.SupportedFormats(),
				"baseURL": cfg.Brain.BaseURL, "apiKey": "",
				"apiKeySet": cfg.Brain.APIKey != "" || os.Getenv(cfg.Brain.APIKeyEnv) != "",
				"chatModel": cfg.Brain.Model, "growthModel": consoleGrowthModel(h.svc),
				"webSearch": "", "embedding": cfg.Memory.EmbeddingProvider != "", "image": false,
				// Embedding is its own connection: a different protocol, endpoint
				// and model from the chat one. Reporting it lets the settings page
				// configure it instead of guessing.
				"embeddingConfig": map[string]any{
					"format":    embeddingFormatLabel(cfg.Memory.EmbeddingProvider),
					"baseURL":   cfg.Memory.EmbeddingBaseURL,
					"model":     cfg.Memory.EmbeddingModel,
					"apiKeyEnv": cfg.Memory.EmbeddingAPIKeyEnv,
					"apiKeySet": cfg.Memory.EmbeddingAPIKeyEnv != "" && os.Getenv(cfg.Memory.EmbeddingAPIKeyEnv) != "",
				},
			})
		}
		if method != "PUT" && method != "PATCH" {
			return consoleError(405)
		}
		var body struct {
			Format          *string `json:"format"`
			BaseURL         *string `json:"baseURL"`
			APIKey          *string `json:"apiKey"`
			ChatModel       *string `json:"chatModel"`
			GrowthModel     *string `json:"growthModel"`
			WebSearch       any     `json:"webSearch"`
			Embedding       bool    `json:"embedding"`
			Image           bool    `json:"image"`
			EmbeddingConfig *struct {
				Format    *string `json:"format"`
				BaseURL   *string `json:"baseURL"`
				Model     *string `json:"model"`
				APIKeyEnv *string `json:"apiKeyEnv"`
			} `json:"embeddingConfig"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		if (body.WebSearch != nil && body.WebSearch != false && body.WebSearch != "") || body.Image {
			return consoleError(501)
		}
		if body.EmbeddingConfig != nil {
			if body.EmbeddingConfig.Format != nil {
				provider, err := embeddingProviderForFormat(*body.EmbeddingConfig.Format)
				if err != nil {
					return consoleError(400)
				}
				body.EmbeddingConfig.Format = &provider
			}
		}
		if body.GrowthModel != nil {
			if err := h.mutateConsole(func(d *consoleState, _ *store.State) error {
				d.Settings["growth.model"] = *body.GrowthModel
				return nil
			}); err != nil {
				return consoleInternal(err)
			}
		}
		// The format is validated before it is stored: an unsupported value would
		// otherwise surface later as a confusing request-shape error.
		if body.Format != nil {
			normalized, formatErr := llm.NormalizeFormat(*body.Format)
			if formatErr != nil {
				return consoleError(400)
			}
			body.Format = &normalized
		}
		var keyErr error
		err := h.svc.UpdateConfig(func(cfg *config.Config) {
			if ec := body.EmbeddingConfig; ec != nil {
				// The protocol decides which client the embedding call uses;
				// "openai" and "google" are not interchangeable.
				previousEmbedding := cfg.Memory.EmbeddingProvider
				if ec.Format != nil {
					cfg.Memory.EmbeddingProvider = *ec.Format
				}
				if ec.BaseURL != nil {
					cfg.Memory.EmbeddingBaseURL = strings.TrimRight(strings.TrimSpace(*ec.BaseURL), "/")
				}
				if ec.Model != nil {
					cfg.Memory.EmbeddingModel = strings.TrimSpace(*ec.Model)
				}
				if ec.APIKeyEnv != nil {
					cfg.Memory.EmbeddingAPIKeyEnv = strings.TrimSpace(*ec.APIKeyEnv)
				}
				// An empty endpoint means "this protocol's default". So does an
				// endpoint that was only ever the previous protocol's default:
				// changing the protocol must not leave the old host behind.
				if cfg.Memory.EmbeddingProvider != "" {
					untouched := cfg.Memory.EmbeddingBaseURL == "" ||
						cfg.Memory.EmbeddingBaseURL == defaultEmbeddingBaseURL(previousEmbedding)
					if untouched {
						cfg.Memory.EmbeddingBaseURL = defaultEmbeddingBaseURL(cfg.Memory.EmbeddingProvider)
					}
				}
			}
			previousFormat, _ := llm.NormalizeFormat(cfg.Brain.Format)
			if body.Format != nil {
				cfg.Brain.Format = *body.Format
			}
			if body.BaseURL != nil {
				cfg.Brain.BaseURL = strings.TrimRight(strings.TrimSpace(*body.BaseURL), "/")
			}
			// An empty base URL means "the default for this protocol", so
			// choosing a protocol is enough to get a usable connection. A URL
			// that was only ever the previous protocol's default follows the
			// new one too; a URL the operator actually chose is left alone.
			untouched := cfg.Brain.BaseURL == "" || cfg.Brain.BaseURL == llm.DefaultBaseURL(previousFormat)
			if cfg.Brain.BaseURL == "" || (untouched && previousFormat != cfg.Brain.Format) {
				cfg.Brain.BaseURL = llm.DefaultBaseURL(cfg.Brain.Format)
			}
			if body.ChatModel != nil {
				cfg.Brain.Model = *body.ChatModel
			}
			if body.APIKey != nil && *body.APIKey != "" && *body.APIKey != "***" {
				if looksLikeAddress(*body.APIKey) {
					keyErr = errKeyLooksLikeAddress
					return
				}
				cfg.Brain.APIKey = strings.TrimSpace(*body.APIKey)
			}
		})
		if keyErr != nil {
			return c.JSON(400, map[string]any{"error": "bad_api_key", "detail": keyErr.Error()})
		}
		if err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"ok": true})
	}
	if path == "persona-rules" {
		if method == "GET" {
			return consoleOK(c, map[string]any{"content": h.svc.Config().Person.Boundaries, "enabled": h.svc.ConsoleRulesEnabled()})
		}
		if method != "PUT" {
			return consoleError(405)
		}
		var body struct {
			Content string `json:"content"`
			Enabled *bool  `json:"enabled"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		if err := h.svc.UpdateConfig(func(cfg *config.Config) { cfg.Person.Boundaries = body.Content }); err != nil {
			return consoleInternal(err)
		}
		if body.Enabled != nil {
			if err := h.mutateConsole(func(d *consoleState, _ *store.State) error { d.Settings["rules.enabled"] = *body.Enabled; return nil }); err != nil {
				return consoleInternal(err)
			}
		}
		return consoleOK(c, map[string]any{"content": body.Content, "enabled": h.svc.ConsoleRulesEnabled()})
	}
	if path == "onboarding" && method == "GET" {
		st := h.svc.st.Snapshot()
		d, err := readConsole(&st)
		if err != nil {
			return consoleInternal(err)
		}
		cfg := h.svc.Config()
		return consoleOK(c, map[string]any{"completed": d.Onboarded, "steps": map[string]bool{"model": h.svc.LLM() != nil, "persona": cfg.Person.Self != "", "wechat": false}})
	}
	if path == "onboarding/complete" && method == "POST" {
		if h.svc.LLM() == nil {
			return consoleError(409)
		}
		err := h.mutateConsole(func(d *consoleState, _ *store.State) error { d.Onboarded = true; return nil })
		if err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"ok": true})
	}
	if path == "onboarding/test-model" && method == "POST" {
		var body struct {
			BaseURL string `json:"baseUrl"`
			APIKey  string `json:"apiKey"`
			Model   string `json:"model"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		cfg := h.svc.Config().Brain
		if body.BaseURL != "" {
			cfg.BaseURL = body.BaseURL
		}
		if body.APIKey != "" {
			cfg.APIKey = body.APIKey
		}
		if body.Model != "" {
			cfg.Model = body.Model
		}
		client, err := llm.New(cfg)
		if err != nil {
			return consoleError(400)
		}
		start := time.Now()
		_, err = client.Chat(c.Request().Context(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "Reply ok"}}, MaxTokens: 8})
		if err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"ok": true, "model": client.Model(), "latencyMs": time.Since(start).Milliseconds()})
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
