package app

import (
	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
	"os"
	"strings"
)

func (h *Handler) modelSettingsRoute(c echo.Context) error { return h.modelSettingsHTTP(c, false) }

// One reader/writer for model configuration; the compatibility endpoint only
// changes the envelope. Runtime consumers retain their existing config owner.
func (h *Handler) modelSettingsHTTP(c echo.Context, compat bool) error {
	respond := func(value any) error {
		if compat {
			return consoleOK(c, value)
		}
		return c.JSON(200, value)
	}
	method := c.Request().Method
	cfg := h.svc.Config()
	if method == "GET" {
		format, _ := llm.NormalizeFormat(cfg.Brain.Format)
		return respond(map[string]any{
			"format": format, "formats": llm.SupportedProviderFormats(),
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
	// The format is validated before it is stored: an unsupported value would
	// otherwise surface later as a confusing request-shape error.
	if body.Format != nil {
		normalized, formatErr := llm.NormalizeFormat(*body.Format)
		if formatErr != nil {
			return consoleError(400)
		}
		body.Format = &normalized
	}
	if body.APIKey != nil && *body.APIKey != "" && *body.APIKey != "***" && looksLikeAddress(*body.APIKey) {
		return c.JSON(400, map[string]any{"error": "bad_api_key", "detail": errKeyLooksLikeAddress.Error()})
	}
	if body.GrowthModel != nil {
		if err := h.mutateConsole(func(d *consoleState, _ *store.State) error {
			d.Settings["growth.model"] = *body.GrowthModel
			return nil
		}); err != nil {
			return consoleInternal(err)
		}
	}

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
			cfg.Brain.APIKey = strings.TrimSpace(*body.APIKey)
		}
	})
	if err != nil {
		return consoleInternal(err)
	}
	return respond(map[string]any{"ok": true})
}
