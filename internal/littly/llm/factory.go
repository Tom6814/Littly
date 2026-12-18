package llm

// One model connection is described by config.Brain. The protocol is explicit
// rather than inferred from the base URL: a provider that speaks the Anthropic
// Messages API, the OpenAI Responses API or the Gemini generateContent API must
// not be forced through the chat-completions shape, because the shapes differ in
// where the system message, the tool calls and the tool results live.

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/tom6814/littly/internal/littly/config"
)

// Protocol names accepted by Brain.Format.
const (
	// FormatOpenAI is the classic chat/completions shape. It is the default so
	// an existing configuration keeps working without an edit.
	FormatOpenAI = "openai"
	// FormatResponses is the OpenAI Responses API.
	FormatResponses = "responses"
	// FormatAnthropic is the Anthropic Messages API.
	FormatAnthropic = "anthropic"
	// FormatGoogle is the Gemini generateContent API.
	FormatGoogle = "google"
	// FormatLocal is the deterministic offline development model.
	FormatLocal = "local"
)

// SupportedFormats lists the accepted values, for settings validation and for
// the UI to render without duplicating the list.
func SupportedFormats() []string {
	return []string{FormatOpenAI, FormatResponses, FormatAnthropic, FormatGoogle, FormatLocal}
}

// SupportedProviderFormats lists remote provider protocols that may be stored
// in operator/provider settings. The offline local model is a development
// runtime seam, not a provider protocol.
func SupportedProviderFormats() []string {
	return []string{FormatOpenAI, FormatResponses, FormatAnthropic, FormatGoogle}
}

// NormalizeFormat maps a user-supplied value onto a canonical format name. An
// empty value means the default. Common aliases are accepted so an operator does
// not have to know our internal spelling.
func NormalizeFormat(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "openai", "chat", "chat_completions", "chat-completions", "compatible":
		return FormatOpenAI, nil
	case "responses", "openai-responses", "responses_api", "responses-api":
		return FormatResponses, nil
	case "anthropic", "claude", "anthropic-messages", "messages":
		return FormatAnthropic, nil
	case "google", "gemini", "google-generative-ai", "generatecontent":
		return FormatGoogle, nil
	case "local", "offline", "dev", "fake":
		return FormatLocal, nil
	default:
		return "", fmt.Errorf("unsupported model format %q (want one of: %s)",
			raw, strings.Join(SupportedFormats(), ", "))
	}
}

// DefaultBaseURL is the endpoint used when the operator left it empty.
func DefaultBaseURL(format string) string {
	switch format {
	case FormatLocal:
		return ""
	case FormatAnthropic:
		return "https://api.anthropic.com"
	case FormatGoogle:
		return "https://generativelanguage.googleapis.com"
	default:
		return "https://api.deepseek.com"
	}
}

// New builds the client for one configuration. The concrete type differs per
// protocol, so every caller uses Client and never the concrete struct.
func New(cfg config.Brain) (Client, error) {
	format, err := NormalizeFormat(cfg.Format)
	if err != nil {
		return nil, err
	}
	key := resolveAPIKey(cfg)
	if key == "" && format != FormatLocal {
		return nil, ErrMissingKey
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = DefaultBaseURL(format)
	}
	timeout := cfg.TimeoutSeconds
	if timeout <= 0 {
		timeout = 90
	}
	common := wireConfig{
		baseURL:         base,
		model:           cfg.Model,
		apiKey:          key,
		temp:            cfg.Temperature,
		maxTok:          cfg.MaxTokens,
		http:            newHTTPClient(time.Duration(timeout) * time.Second),
		thinking:        strings.ToLower(strings.TrimSpace(cfg.Thinking)),
		reasoningEffort: strings.ToLower(strings.TrimSpace(cfg.ReasoningEffort)),
		stream:          strings.ToLower(strings.TrimSpace(cfg.Stream)),
	}
	switch format {
	case FormatLocal:
		return localClient{}, nil
	case FormatResponses:
		return &responsesClient{cfg: common}, nil
	case FormatAnthropic:
		return &anthropicClient{cfg: common}, nil
	case FormatGoogle:
		return &googleClient{cfg: common}, nil
	default:
		return &chatClient{cfg: common}, nil
	}
}

// NewForFormat builds a client for one format without a full config, used by
// narrow subsystems (the vision captioner) that know their own endpoint.
func NewForFormat(format, baseURL, model, apiKey string, timeoutSeconds, maxTokens int) (Client, error) {
	return New(config.Brain{
		Format: format, BaseURL: baseURL, Model: model, APIKey: apiKey,
		TimeoutSeconds: timeoutSeconds, MaxTokens: maxTokens,
		Thinking: os.Getenv("LITTLY_THINKING"), ReasoningEffort: os.Getenv("LITTLY_REASONING_EFFORT"), Stream: os.Getenv("LITTLY_STREAM"),
	})
}

// resolveAPIKey follows the existing precedence: explicit key, then the named
// environment variable, then the two conventional variables.
func resolveAPIKey(cfg config.Brain) string {
	if cfg.APIKey != "" {
		return cfg.APIKey
	}
	if cfg.DisableEnvAPIKeyFallback {
		return ""
	}
	if cfg.APIKeyEnv != "" {
		if v := strings.TrimSpace(os.Getenv(cfg.APIKeyEnv)); v != "" {
			return v
		}
	}
	for _, name := range []string{"LITTLY_API_KEY", "DEEPSEEK_API_KEY", "OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY"} {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			return v
		}
	}
	return ""
}

// wireConfig is the shared connection state of every protocol client.
type wireConfig struct {
	baseURL         string
	thinking        string
	reasoningEffort string
	stream          string
	model           string
	apiKey          string
	temp            float64
	maxTok          int
	http            httpDoer
}

// maxTokens resolves the per-request limit against the configured default, so a
// caller that asks for a short answer gets one and a caller that says nothing
// gets the configured budget.
func (c wireConfig) maxTokens(req Request) int {
	if req.MaxTokens > 0 {
		return req.MaxTokens
	}
	return c.maxTok
}

// protocolCarriesImages reports whether a protocol implementation renders image
// parts. Anthropic and Gemini accept images natively, but this client does not
// encode them yet; reporting false keeps a caller from believing the picture was
// delivered when it was not.
func protocolCarriesImages(format string) bool {
	normalized, err := NormalizeFormat(format)
	if err != nil {
		return false
	}
	return normalized == FormatOpenAI || normalized == FormatResponses
}

// CarriesImages exposes the same fact to callers outside this package.
func CarriesImages(format string) bool { return protocolCarriesImages(format) }
