package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

type ToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type Message struct {
	Role             Role       `json:"role"`
	Content          string     `json:"content"`
	ReasoningContent string     `json:"reasoning_content,omitempty"`
	ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string     `json:"tool_call_id,omitempty"`
	Name             string     `json:"name,omitempty"`
	ImageURLs        []string   `json:"image_urls,omitempty"`
}

type Tool struct {
	Type     string      `json:"type"`
	Function FunctionDef `json:"function"`
}

type FunctionDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type Request struct {
	Messages    []Message
	Tools       []Tool
	Temperature float64
	MaxTokens   int
}

type Response struct {
	Content          string
	ReasoningContent string
	ToolCalls        []ToolCall
	Usage            Usage
	Model            string
}

type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type Client interface {
	Chat(ctx context.Context, req Request) (Response, error)
	Model() string
}

var ErrMissingKey = errors.New("missing LLM API key (set LITTLY_API_KEY or config brain.api_key)")

// ---------------------------------------------------------------------------
// OpenAI chat/completions (the default protocol)
// ---------------------------------------------------------------------------

// chatClient speaks the chat/completions shape. It is the default because it is
// what most compatible endpoints implement, including DeepSeek.
type chatClient struct{ cfg wireConfig }

func (c *chatClient) Model() string { return c.cfg.model }

type chatMessage struct {
	Role             string     `json:"role"`
	Content          any        `json:"content"`
	ReasoningContent string     `json:"reasoning_content,omitempty"`
	ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string     `json:"tool_call_id,omitempty"`
	Name             string     `json:"name,omitempty"`
}

type chatRequest struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	Tools       []Tool        `json:"tools,omitempty"`
	Temperature float64       `json:"temperature"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
	Stream      bool          `json:"stream"`
	// DeepSeek V4 thinking mode is enabled by default. Tool-call history must
	// then carry reasoning_content across every round; the service does not
	// persist that private chain, so explicitly disable thinking for this
	// OpenAI-compatible endpoint. Reasoning fields remain supported if a future
	// model/provider returns them.
	Thinking map[string]string `json:"thinking,omitempty"`
}

type chatResponse struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Index   int         `json:"index"`
		Message chatMessage `json:"message"`
		Reason  string      `json:"finish_reason"`
	} `json:"choices"`
	Usage Usage `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

func (c *chatClient) Chat(ctx context.Context, req Request) (Response, error) {
	messages := make([]chatMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		messages = append(messages, chatMessage{
			Role:             string(m.Role),
			Content:          openAIContent(m),
			ReasoningContent: m.ReasoningContent,
			ToolCalls:        m.ToolCalls,
			ToolCallID:       m.ToolCallID,
			Name:             m.Name,
		})
	}
	body, err := json.Marshal(chatRequest{
		Model: c.cfg.model, Messages: messages, Tools: req.Tools,
		Temperature: req.Temperature, MaxTokens: c.cfg.maxTokens(req),
		Thinking: map[string]string{"type": "disabled"},
	})
	if err != nil {
		return Response{}, err
	}
	raw, err := c.cfg.postJSON(ctx, c.cfg.baseURL+"/chat/completions", body, map[string]string{
		"Authorization": "Bearer " + c.cfg.apiKey,
	})
	if err != nil {
		return Response{}, err
	}
	var decoded chatResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return Response{}, fmt.Errorf("llm decode: %w", err)
	}
	if decoded.Error != nil {
		return Response{}, fmt.Errorf("llm error: %s", decoded.Error.Message)
	}
	if len(decoded.Choices) == 0 {
		return Response{}, fmt.Errorf("llm returned no choices")
	}
	choice := decoded.Choices[0]
	text, _ := choice.Message.Content.(string)
	return Response{
		Content:          text,
		ReasoningContent: choice.Message.ReasoningContent,
		ToolCalls:        choice.Message.ToolCalls,
		Usage:            decoded.Usage,
		Model:            decoded.Model,
	}, nil
}

// openAIContent keeps the text-only shape when there is no image, and switches
// to the parts array only when an image is actually attached.
func openAIContent(m Message) any {
	if len(m.ImageURLs) == 0 {
		return m.Content
	}
	parts := []map[string]any{{"type": "text", "text": m.Content}}
	for _, image := range m.ImageURLs {
		parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]string{"url": image}})
	}
	return parts
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// ExtractJSON returns the first complete JSON object in s.
func ExtractJSON(s string) (string, bool) {
	start := strings.IndexByte(s, '{')
	if start < 0 {
		return "", false
	}
	depth := 0
	inStr := false
	esc := false
	for i := start; i < len(s); i++ {
		c := s[i]
		if inStr {
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[start : i+1], true
			}
		}
	}
	return "", false
}

// ParseJSONInto extracts and decodes the first JSON object.
func ParseJSONInto(s string, v any) error {
	js, ok := ExtractJSON(s)
	if !ok {
		return fmt.Errorf("no JSON object in model output")
	}
	return json.Unmarshal([]byte(js), v)
}

// ---------------------------------------------------------------------------
// Shared transport
// ---------------------------------------------------------------------------

// httpDoer is the subset of http.Client the clients need, so a test can point a
// client at a local server.
type httpDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

func newHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout}
}

// postJSON sends one request and returns the body.
//
// A 429 or a 5xx is retried; a 4xx is returned immediately because repeating a
// malformed or unauthorised request only wastes the caller's turn. The error
// text carries the provider's own message so a bad model name or a rejected key
// is visible instead of being reported as a generic failure.
func (c wireConfig) postJSON(ctx context.Context, url string, body []byte, headers map[string]string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * 2 * time.Second):
			}
		}
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		for key, value := range headers {
			httpReq.Header.Set(key, value)
		}
		resp, err := c.http.Do(httpReq)
		if err != nil {
			lastErr = err
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("llm http %d: %s", resp.StatusCode, truncate(string(raw), 400))
			continue
		}
		if resp.StatusCode >= 400 {
			return nil, fmt.Errorf("llm http %d: %s", resp.StatusCode, truncate(string(raw), 600))
		}
		return raw, nil
	}
	return nil, fmt.Errorf("llm failed: %w", lastErr)
}

// schemaForProvider returns a copy of a tool schema with keys a given provider
// rejects removed. It never changes the meaning: an unknown keyword is dropped,
// not rewritten into something else.
func schemaForProvider(schema map[string]any, dropKeys ...string) map[string]any {
	drop := map[string]bool{}
	for _, k := range dropKeys {
		drop[k] = true
	}
	out := map[string]any{}
	for k, v := range schema {
		if drop[k] {
			continue
		}
		out[k] = sanitizeSchemaValue(v, drop)
	}
	return out
}

func sanitizeSchemaValue(v any, drop map[string]bool) any {
	switch typed := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, inner := range typed {
			if drop[k] {
				continue
			}
			out[k] = sanitizeSchemaValue(inner, drop)
		}
		return out
	case []any:
		out := make([]any, 0, len(typed))
		for _, item := range typed {
			out = append(out, sanitizeSchemaValue(item, drop))
		}
		return out
	default:
		return v
	}
}

// splitSystem lifts the system messages out of a conversation. The Anthropic and
// Gemini APIs carry the system prompt outside the message list, so the boundary
// has to be explicit instead of being faked with a role.
func splitSystem(messages []Message) (system string, rest []Message) {
	var parts []string
	for _, m := range messages {
		if m.Role == RoleSystem {
			if strings.TrimSpace(m.Content) != "" {
				parts = append(parts, m.Content)
			}
			continue
		}
		rest = append(rest, m)
	}
	return strings.Join(parts, "\n\n"), rest
}
