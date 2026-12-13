package llm

import (
	"bufio"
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
	// StreamEvents preserves the provider-original SSE chunk payloads in
	// arrival order. They are observability metadata, not a merged transcript.
	StreamEvents []json.RawMessage

	Provider           string
	ProviderResponseID string
	ProviderRequestID  string
	ThinkingEnabled    bool
	ReasoningEffort    string
	Streaming          bool
	Complete           bool
}

type Usage struct {
	PromptTokens      int `json:"prompt_tokens"`
	CompletionTokens  int `json:"completion_tokens"`
	TotalTokens       int `json:"total_tokens"`
	CompletionDetails struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details,omitempty"`
}

type Client interface {
	Chat(ctx context.Context, req Request) (Response, error)
	Model() string
}

var ErrMissingKey = errors.New("missing LLM API key (set LITTLY_API_KEY or config brain.api_key)")

// PartialResponseError carries an incomplete streaming response. The partial
// content is observability evidence only; callers must still treat the call as
// failed rather than accepting a partial utterance as final speech.
type PartialResponseError struct {
	Response Response
	Err      error
}

func (e *PartialResponseError) Error() string {
	if e == nil || e.Err == nil {
		return "partial llm response"
	}
	return e.Err.Error()
}
func (e *PartialResponseError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// ---------------------------------------------------------------------------
// OpenAI chat/completions (the default protocol)
// ---------------------------------------------------------------------------

// chatClient speaks the chat/completions shape. It is the default because it is
// what most compatible endpoints implement, including DeepSeek.
type chatClient struct{ cfg wireConfig }

func (c *chatClient) Model() string { return c.cfg.model }

// SupportsReasoningPassback reports the provider-local requirement to replay
// assistant reasoning_content through tool-calling history. It is deliberately
// not part of Client: callers may probe it optionally instead of forcing every
// provider/fake to know DeepSeek vocabulary.
func (c *chatClient) SupportsReasoningPassback() bool {
	return c.isDeepSeek() && c.thinkingEnabled()
}

// ProviderName is another optional capability probe used only for diagnostics.
func (c *chatClient) ProviderName() string {
	if c.isDeepSeek() {
		return "deepseek"
	}
	return "openai-compatible"
}

type chatMessage struct {
	Role             string     `json:"role"`
	Content          any        `json:"content"`
	ReasoningContent string     `json:"reasoning_content,omitempty"`
	ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string     `json:"tool_call_id,omitempty"`
	Name             string     `json:"name,omitempty"`
}

type chatRequest struct {
	Model         string        `json:"model"`
	Messages      []chatMessage `json:"messages"`
	Tools         []Tool        `json:"tools,omitempty"`
	Temperature   float64       `json:"temperature"`
	MaxTokens     int           `json:"max_tokens,omitempty"`
	Stream        bool          `json:"stream"`
	StreamOptions *struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options,omitempty"`
	// DeepSeek thinking mode is enabled only when the endpoint/model is known
	// to support it (or the operator explicitly asks). For tool-calling
	// conversations, reasoning_content is carried back on assistant messages;
	// it is never fabricated for providers that do not return it.
	Thinking        map[string]string `json:"thinking,omitempty"`
	ReasoningEffort string            `json:"reasoning_effort,omitempty"`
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
	thinking := c.thinkingEnabled()
	streaming := c.streamingEnabled(thinking)
	reasoningEffort := ""
	if thinking && c.isDeepSeek() {
		reasoningEffort = c.reasoningEffort()
	}
	requestBody := chatRequest{
		Model: c.cfg.model, Messages: messages, Tools: req.Tools,
		Temperature: req.Temperature, MaxTokens: c.cfg.maxTokens(req),
		Stream: streaming, ReasoningEffort: reasoningEffort,
	}
	if streaming {
		requestBody.StreamOptions = &struct {
			IncludeUsage bool `json:"include_usage"`
		}{IncludeUsage: true}
	}
	if c.isDeepSeek() {
		// DeepSeek enables thinking server-side unless told otherwise. The
		// shared transport remains conservative for legacy callers, while v3
		// explicitly sets enabled at its runtime boundary. Non-DeepSeek providers
		// never receive this provider-local control.
		state := "enabled"
		if !thinking {
			state = "disabled"
		}
		requestBody.Thinking = map[string]string{"type": state}
	}
	body, err := json.Marshal(requestBody)
	if err != nil {
		return Response{}, err
	}
	meta := c.responseMeta(thinking, streaming, reasoningEffort)
	if streaming {
		return c.chatStream(ctx, body, meta)
	}
	raw, headers, err := c.cfg.postJSONDetailed(ctx, c.cfg.baseURL+"/chat/completions", body, map[string]string{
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
	meta.Content = text
	meta.ReasoningContent = choice.Message.ReasoningContent
	meta.ToolCalls = choice.Message.ToolCalls
	meta.Usage = decoded.Usage
	if decoded.Model != "" {
		meta.Model = decoded.Model
	}
	meta.ProviderResponseID = decoded.ID
	meta.ProviderRequestID = providerRequestID(headers)
	meta.Complete = true
	return meta, nil
}

func (c *chatClient) isDeepSeek() bool {
	return strings.Contains(strings.ToLower(c.cfg.baseURL), "deepseek") || strings.HasPrefix(strings.ToLower(c.cfg.model), "deepseek")
}

func (c *chatClient) thinkingEnabled() bool {
	switch c.cfg.thinking {
	case "enabled", "on", "true":
		return true
	case "disabled", "off", "false":
		return false
	default:
		// Thinking is opt-in at this shared transport layer. DeepSeek enables
		// it server-side when requested, but legacy callers may still be unable
		// to replay reasoning_content through tool rounds; silently opting them
		// in would break their protocol continuity.
		return false
	}
}

func (c *chatClient) reasoningEffort() string {
	if c.cfg.reasoningEffort != "" {
		return c.cfg.reasoningEffort
	}
	if c.isDeepSeek() {
		return "high"
	}
	return ""
}

func (c *chatClient) streamingEnabled(thinking bool) bool {
	switch c.cfg.stream {
	case "always", "on", "true", "enabled":
		return true
	case "never", "off", "false", "disabled":
		return false
	default:
		return thinking && c.isDeepSeek()
	}
}

func (c *chatClient) responseMeta(thinking, streaming bool, reasoningEffort string) Response {
	provider := "openai-compatible"
	if c.isDeepSeek() {
		provider = "deepseek"
	}
	return Response{
		Provider: provider, Model: c.cfg.model, ThinkingEnabled: thinking,
		ReasoningEffort: reasoningEffort, Streaming: streaming,
	}
}

type chatStreamToolCallDelta struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type chatStreamChunk struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			Content          string                    `json:"content"`
			ReasoningContent string                    `json:"reasoning_content"`
			ToolCalls        []chatStreamToolCallDelta `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *Usage `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

func mergeStreamToolCall(calls []ToolCall, delta chatStreamToolCallDelta) []ToolCall {
	idx := delta.Index
	if idx < 0 {
		idx = 0
	}
	for len(calls) <= idx {
		calls = append(calls, ToolCall{Type: "function"})
	}
	call := &calls[idx]
	if delta.ID != "" {
		call.ID = delta.ID
	}
	if delta.Type != "" {
		call.Type = delta.Type
	} else if call.Type == "" {
		call.Type = "function"
	}
	if delta.Function.Name != "" {
		call.Function.Name += delta.Function.Name
	}
	call.Function.Arguments += delta.Function.Arguments
	return calls
}

// chatStream consumes DeepSeek/OpenAI SSE chunks while keeping reasoning and
// final content as separate accumulators. EOF before [DONE] is partial evidence,
// never a complete message.
func (c *chatClient) chatStream(ctx context.Context, body []byte, meta Response) (Response, error) {
	var resp *http.Response
	for attempt := 0; ; attempt++ {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.baseURL+"/chat/completions", bytes.NewReader(body))
		if err != nil {
			return Response{}, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "text/event-stream")
		httpReq.Header.Set("Authorization", "Bearer "+c.cfg.apiKey)
		resp, err = c.cfg.http.Do(httpReq)
		if err != nil {
			return meta, err
		}
		meta.ProviderRequestID = providerRequestID(resp.Header)
		if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500) && attempt < 2 {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
			_ = resp.Body.Close()
			select {
			case <-ctx.Done():
				return meta, ctx.Err()
			case <-time.After(time.Duration(attempt+1) * 300 * time.Millisecond):
			}
			continue
		}
		break
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return meta, fmt.Errorf("llm http %d: %s", resp.StatusCode, truncate(string(raw), 600))
	}
	reader := bufio.NewReaderSize(resp.Body, 64*1024)
	done := false
	for {
		line, readErr := reader.ReadString('\n')
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "data:") {
			payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
			if payload == "[DONE]" {
				done = true
				break
			}
			if payload != "" {
				var chunk chatStreamChunk
				if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
					return meta, &PartialResponseError{Response: meta, Err: fmt.Errorf("llm stream decode: %w", err)}
				}
				meta.StreamEvents = append(meta.StreamEvents, append(json.RawMessage(nil), payload...))
				if chunk.Error != nil {
					return meta, &PartialResponseError{Response: meta, Err: fmt.Errorf("llm stream error: %s", chunk.Error.Message)}
				}
				if chunk.ID != "" {
					meta.ProviderResponseID = chunk.ID
				}
				if chunk.Model != "" {
					meta.Model = chunk.Model
				}
				if len(chunk.Choices) > 0 {
					delta := chunk.Choices[0].Delta
					meta.ReasoningContent += delta.ReasoningContent
					meta.Content += delta.Content
					for _, call := range delta.ToolCalls {
						meta.ToolCalls = mergeStreamToolCall(meta.ToolCalls, call)
					}
				}
				if chunk.Usage != nil {
					meta.Usage = *chunk.Usage
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				if done {
					break
				}
				return meta, &PartialResponseError{Response: meta, Err: fmt.Errorf("llm stream ended before [DONE]")}
			}
			return meta, &PartialResponseError{Response: meta, Err: readErr}
		}
	}
	if !done {
		return meta, &PartialResponseError{Response: meta, Err: fmt.Errorf("llm stream incomplete")}
	}
	meta.Complete = true
	return meta, nil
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
	raw, _, err := c.postJSONDetailed(ctx, url, body, headers)
	return raw, err
}

func (c wireConfig) postJSONDetailed(ctx context.Context, url string, body []byte, headers map[string]string) ([]byte, http.Header, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * 2 * time.Second):
			}
		}
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return nil, nil, err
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
			return nil, resp.Header, fmt.Errorf("llm http %d: %s", resp.StatusCode, truncate(string(raw), 600))
		}
		return raw, resp.Header, nil
	}
	return nil, nil, fmt.Errorf("llm failed: %w", lastErr)
}

func providerRequestID(headers http.Header) string {
	if headers == nil {
		return ""
	}
	for _, key := range []string{"x-ds-trace-id", "x-request-id", "request-id"} {
		if value := strings.TrimSpace(headers.Get(key)); value != "" {
			return value
		}
	}
	return ""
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
