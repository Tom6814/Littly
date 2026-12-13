package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/labstack/echo/v4"
)

// The model connection already exists in Memoh as a provider record: a name, a
// client type, an endpoint and a key. Retyping all of that into Littly's settings
// is how the two drift apart — the operator ends up with a working provider in one
// place and a stale endpoint in the other.
//
// This endpoint exposes the providers that are already configured so the
// settings page can offer them. It reads; it never writes a provider.

// aiProviderOption is one provider the operator can point the chat model at.
type aiProviderOption struct {
	ID string `json:"id"`
	// Name is what the operator called it, so the choice is recognisable.
	Name string `json:"name"`
	// ClientType is Memoh's own name for the protocol.
	ClientType string `json:"clientType"`
	// Format is the protocol in Littly's vocabulary.
	Format string `json:"format"`
	// BaseURL is the endpoint recorded on the provider, if any.
	BaseURL string `json:"baseURL"`
	// Enabled reports whether the provider is switched on in Memoh.
	Enabled bool `json:"enabled"`
	// Models is the chat-capable model ids recorded for this provider.
	Models []string `json:"models"`
	// EmbeddingModels are the embedding-capable ones, for the embedding picker.
	EmbeddingModels []string `json:"embeddingModels"`
	// HasKey reports whether a credential exists, never the credential itself.
	HasKey bool `json:"hasKey"`
}

// llmFormatForClientType maps a Memoh client type onto the protocol this package
// speaks. An unsupported type is reported as empty rather than guessed.
func llmFormatForClientType(clientType string) string {
	switch clientType {
	case "openai-completions":
		return llm.FormatOpenAI
	case "openai-responses":
		return llm.FormatResponses
	case "anthropic-messages":
		return llm.FormatAnthropic
	case "google-generative-ai":
		return llm.FormatGoogle
	default:
		return ""
	}
}

// consoleAIProviders lists the configured providers.
//
// When the service runs without the Memoh database (an isolated instance) there
// is nothing to list, and that is reported explicitly instead of returning an
// empty list that looks like "you have configured nothing".
func (h *Handler) consoleAIProviders(c echo.Context) error {
	if c.Request().Method != "GET" {
		return consoleError(405)
	}
	pool := h.svc.pool
	if pool == nil {
		return consoleOK(c, map[string]any{
			"available": false,
			"providers": []aiProviderOption{},
			"note":      "这个实例没有连接 Memoh 数据库，只能手动填写",
			"formats":   llm.SupportedProviderFormats(),
		})
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 5*time.Second)
	defer cancel()
	rows, err := pool.Query(ctx, `
		SELECT p.id::text, p.name, p.client_type, p.enable,
		       COALESCE(p.config->>'base_url', ''),
		       COALESCE(p.config->>'api_key', '') <> ''
		FROM providers p
		WHERE p.enable = true
		ORDER BY p.name`)
	if err != nil {
		return consoleInternal(err)
	}
	defer rows.Close()

	options := []aiProviderOption{}
	byID := map[string]int{}
	for rows.Next() {
		var opt aiProviderOption
		if err := rows.Scan(&opt.ID, &opt.Name, &opt.ClientType, &opt.Enabled, &opt.BaseURL, &opt.HasKey); err != nil {
			return consoleInternal(err)
		}
		opt.Format = llmFormatForClientType(opt.ClientType)
		opt.Models = []string{}
		opt.EmbeddingModels = []string{}
		byID[opt.ID] = len(options)
		options = append(options, opt)
	}
	if err := rows.Err(); err != nil {
		return consoleInternal(err)
	}

	// Models are listed separately so a provider without models still shows up.
	modelRows, err := pool.Query(ctx, `
		SELECT provider_id::text, model_id, COALESCE(type, 'chat')
		FROM models
		WHERE enable = true
		ORDER BY model_id`)
	if err != nil {
		return consoleInternal(err)
	}
	defer modelRows.Close()
	for modelRows.Next() {
		var providerID, modelID, modelType string
		if err := modelRows.Scan(&providerID, &modelID, &modelType); err != nil {
			return consoleInternal(err)
		}
		index, ok := byID[providerID]
		if !ok {
			continue
		}
		switch modelType {
		case "embedding":
			options[index].EmbeddingModels = append(options[index].EmbeddingModels, modelID)
		case "chat":
			options[index].Models = append(options[index].Models, modelID)
		}
	}
	if err := modelRows.Err(); err != nil {
		return consoleInternal(err)
	}

	return consoleOK(c, map[string]any{
		"available": true,
		"providers": options,
		"formats":   llm.SupportedProviderFormats(),
	})
}

// providerWriteRequest is the shape the settings page sends to create or edit a
// provider. Fields are pointers so "not sent" and "set to empty" stay distinct.
type providerWriteRequest struct {
	ID      string   `json:"id"`
	Name    *string  `json:"name"`
	Format  *string  `json:"format"`
	BaseURL *string  `json:"baseURL"`
	APIKey  *string  `json:"apiKey"`
	Enabled *bool    `json:"enabled"`
	Models  []string `json:"models"`
	Delete  bool     `json:"delete"`
}

// clientTypeForFormat is the inverse of llmFormatForClientType: it maps the
// protocol the settings page shows onto the value Memoh stores on a provider.
func clientTypeForFormat(format string) (string, error) {
	normalized, err := llm.NormalizeFormat(format)
	if err != nil {
		return "", err
	}
	switch normalized {
	case llm.FormatOpenAI:
		return "openai-completions", nil
	case llm.FormatResponses:
		return "openai-responses", nil
	case llm.FormatAnthropic:
		return "anthropic-messages", nil
	case llm.FormatGoogle:
		return "google-generative-ai", nil
	default:
		return "", fmt.Errorf("unsupported format %q", format)
	}
}

// consoleAIProviderWrite creates, edits or deletes a provider.
//
// This writes the same table the Memoh UI writes. Littly runs inside Memoh, so a
// second copy of the provider list would be a second thing to keep in step — the
// endpoint the chat uses and the endpoint Memoh shows must be one record.
func (h *Handler) consoleAIProviderWrite(c echo.Context) error {
	if c.Request().Method != "POST" {
		return consoleError(405)
	}
	pool := h.svc.pool
	if pool == nil {
		return c.JSON(503, map[string]any{
			"error": "providers_unavailable",
			"note":  "这个实例没有连接 Memoh 数据库，无法保存提供方",
		})
	}
	var body providerWriteRequest
	if err := consoleBody(c, &body); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 8*time.Second)
	defer cancel()

	if body.Delete {
		if strings.TrimSpace(body.ID) == "" {
			return consoleError(400)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM providers WHERE id = $1::uuid`, body.ID); err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"deleted": true})
	}

	// Validate before touching the table: a half-valid provider that the chat
	// then fails on is worse than a rejected save.
	var clientType string
	if body.Format != nil {
		ct, err := clientTypeForFormat(*body.Format)
		if err != nil {
			return consoleError(400)
		}
		clientType = ct
	}
	if body.BaseURL != nil {
		base := strings.TrimRight(strings.TrimSpace(*body.BaseURL), "/")
		if base != "" && !strings.HasPrefix(base, "https://") && !strings.HasPrefix(base, "http://") {
			return consoleError(400)
		}
	}

	if strings.TrimSpace(body.ID) == "" {
		name := ""
		if body.Name != nil {
			name = strings.TrimSpace(*body.Name)
		}
		if name == "" || clientType == "" {
			return consoleError(400)
		}
		config := map[string]any{}
		if body.BaseURL != nil {
			config["base_url"] = strings.TrimRight(strings.TrimSpace(*body.BaseURL), "/")
		}
		if body.APIKey != nil && *body.APIKey != "" && *body.APIKey != "***" {
			config["api_key"] = *body.APIKey
		}
		raw, _ := json.Marshal(config)
		var id string
		err := pool.QueryRow(ctx, `
			INSERT INTO providers(name, client_type, config)
			VALUES ($1, $2, $3::jsonb)
			RETURNING id::text`, name, clientType, string(raw)).Scan(&id)
		if err != nil {
			return consoleInternal(err)
		}
		if err := h.syncProviderModels(ctx, pool, id, body.Models); err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"id": id, "created": true})
	}

	// Edit. Only the fields that were sent change, so a page that does not show
	// the key cannot wipe it.
	sets := []string{}
	args := []any{strings.TrimSpace(body.ID)}
	if body.Name != nil {
		name := strings.TrimSpace(*body.Name)
		if name == "" {
			return consoleError(400)
		}
		args = append(args, name)
		sets = append(sets, fmt.Sprintf("name = $%d", len(args)))
	}
	if clientType != "" {
		args = append(args, clientType)
		sets = append(sets, fmt.Sprintf("client_type = $%d", len(args)))
	}
	if body.Enabled != nil {
		args = append(args, *body.Enabled)
		sets = append(sets, fmt.Sprintf("enable = $%d", len(args)))
	}
	if body.BaseURL != nil {
		args = append(args, strings.TrimRight(strings.TrimSpace(*body.BaseURL), "/"))
		sets = append(sets, fmt.Sprintf("config = jsonb_set(config, '{base_url}', to_jsonb($%d::text), true)", len(args)))
	}
	if body.APIKey != nil && *body.APIKey != "" && *body.APIKey != "***" {
		args = append(args, *body.APIKey)
		sets = append(sets, fmt.Sprintf("config = jsonb_set(config, '{api_key}', to_jsonb($%d::text), true)", len(args)))
	}
	if len(sets) > 0 {
		sets = append(sets, "updated_at = now()")
		query := fmt.Sprintf("UPDATE providers SET %s WHERE id = $1::uuid", strings.Join(sets, ", "))
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			return consoleInternal(err)
		}
	}
	if body.Models != nil {
		if err := h.syncProviderModels(ctx, pool, strings.TrimSpace(body.ID), body.Models); err != nil {
			return consoleInternal(err)
		}
	}
	return consoleOK(c, map[string]any{"id": strings.TrimSpace(body.ID), "updated": true})
}

// syncProviderModels replaces the chat model list of one provider.
//
// It only touches rows of type "chat": embedding models are configured in the
// embedding section and must not be deleted by saving a chat model list.
func (h *Handler) syncProviderModels(ctx context.Context, pool *pgxpool.Pool, providerID string, models []string) error {
	if _, err := pool.Exec(ctx, `DELETE FROM models WHERE provider_id = $1::uuid AND type = 'chat'`, providerID); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, modelID := range models {
		modelID = strings.TrimSpace(modelID)
		if modelID == "" || seen[modelID] {
			continue
		}
		seen[modelID] = true
		if _, err := pool.Exec(ctx,
			`INSERT INTO models(model_id, provider_id, type) VALUES ($1, $2::uuid, 'chat')
			 ON CONFLICT (provider_id, model_id) DO UPDATE SET enable = true`,
			modelID, providerID); err != nil {
			return err
		}
	}
	return nil
}
