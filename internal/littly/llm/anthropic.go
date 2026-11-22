package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// anthropicClient speaks the Anthropic Messages API.
//
// Differences that matter: the system prompt is a top-level field rather than a
// message, content is a block list, a tool call is a `tool_use` block on an
// assistant message, and a tool result is a `tool_result` block on a *user*
// message. Sending a `tool` role here would be rejected.
type anthropicClient struct{ cfg wireConfig }

func (c *anthropicClient) Model() string { return c.cfg.model }

type anthropicRequest struct {
	Model       string             `json:"model"`
	MaxTokens   int                `json:"max_tokens"`
	System      string             `json:"system,omitempty"`
	Messages    []anthropicMessage `json:"messages"`
	Tools       []anthropicTool    `json:"tools,omitempty"`
	Temperature float64            `json:"temperature,omitempty"`
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content []any  `json:"content"`
}

type anthropicTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema"`
}

type anthropicResponse struct {
	Model   string `json:"model"`
	Content []struct {
		Type  string          `json:"type"`
		Text  string          `json:"text"`
		ID    string          `json:"id"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	} `json:"content"`
	StopReason string `json:"stop_reason"`
	Usage      struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

func (c *anthropicClient) Chat(ctx context.Context, req Request) (Response, error) {
	system, rest := splitSystem(req.Messages)
	messages := make([]anthropicMessage, 0, len(rest))
	for _, m := range rest {
		switch m.Role {
		case RoleTool:
			// A tool result belongs to the next user turn, as a block.
			result := map[string]any{"type": "tool_result", "tool_use_id": m.ToolCallID, "content": m.Content}
			if n := len(messages); n > 0 && messages[n-1].Role == "user" {
				messages[n-1].Content = append(messages[n-1].Content, result)
				continue
			}
			messages = append(messages, anthropicMessage{Role: "user", Content: []any{result}})
		case RoleAssistant:
			blocks := []any{}
			if strings.TrimSpace(m.Content) != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
			}
			for _, call := range m.ToolCalls {
				blocks = append(blocks, map[string]any{
					"type": "tool_use", "id": call.ID, "name": call.Function.Name,
					"input": jsonObjectOrEmpty(call.Function.Arguments),
				})
			}
			if len(blocks) == 0 {
				continue
			}
			messages = append(messages, anthropicMessage{Role: "assistant", Content: blocks})
		default:
			messages = append(messages, anthropicMessage{
				Role: "user", Content: []any{map[string]any{"type": "text", "text": m.Content}},
			})
		}
	}
	tools := make([]anthropicTool, 0, len(req.Tools))
	for _, tool := range req.Tools {
		tools = append(tools, anthropicTool{
			Name: tool.Function.Name, Description: tool.Function.Description,
			// Anthropic rejects JSON Schema keywords outside its subset.
			InputSchema: schemaForProvider(tool.Function.Parameters, "additionalProperties"),
		})
	}
	body, err := json.Marshal(anthropicRequest{
		Model: c.cfg.model, MaxTokens: c.cfg.maxTokens(req), System: system,
		Messages: messages, Tools: tools, Temperature: req.Temperature,
	})
	if err != nil {
		return Response{}, err
	}
	raw, err := c.cfg.postJSON(ctx, c.cfg.baseURL+"/v1/messages", body, map[string]string{
		"x-api-key":         c.cfg.apiKey,
		"anthropic-version": "2023-06-01",
	})
	if err != nil {
		return Response{}, err
	}
	var decoded anthropicResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return Response{}, fmt.Errorf("llm decode: %w", err)
	}
	if decoded.Error != nil {
		return Response{}, fmt.Errorf("llm error: %s", decoded.Error.Message)
	}
	out := Response{
		Model: decoded.Model,
		Usage: Usage{
			PromptTokens: decoded.Usage.InputTokens, CompletionTokens: decoded.Usage.OutputTokens,
			TotalTokens: decoded.Usage.InputTokens + decoded.Usage.OutputTokens,
		},
	}
	var text strings.Builder
	for _, block := range decoded.Content {
		switch block.Type {
		case "text":
			text.WriteString(block.Text)
		case "tool_use":
			arguments := string(block.Input)
			if strings.TrimSpace(arguments) == "" || arguments == "null" {
				arguments = "{}"
			}
			out.ToolCalls = append(out.ToolCalls, newToolCall(block.ID, block.Name, arguments))
		}
	}
	out.Content = text.String()
	return out, nil
}

// jsonObjectOrEmpty turns a tool-call argument string into an object. A malformed
// argument is sent as an empty object rather than as a string, because the
// provider requires an object there and a string would fail the whole turn.
func jsonObjectOrEmpty(raw string) map[string]any {
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return map[string]any{}
	}
	return out
}
