package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// responsesClient speaks the OpenAI Responses API.
//
// It differs from chat/completions in three ways that matter here: the
// conversation is an `input` item list rather than role messages, a tool result
// is its own item type rather than a message with a role, and a tool call comes
// back as an output item with a `call_id` (used to correlate the result) rather
// than inside a message's `tool_calls`.
type responsesClient struct{ cfg wireConfig }

func (c *responsesClient) Model() string { return c.cfg.model }

// responsesItem is one entry of the input list.
type responsesItem struct {
	Type    string `json:"type,omitempty"`
	Role    string `json:"role,omitempty"`
	Content any    `json:"content,omitempty"`
	// Function call (assistant).
	CallID    string `json:"call_id,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
	// Function call output (tool result).
	Output string `json:"output,omitempty"`
}

type responsesTool struct {
	Type        string         `json:"type"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

type responsesRequest struct {
	Model           string          `json:"model"`
	Input           []responsesItem `json:"input"`
	Tools           []responsesTool `json:"tools,omitempty"`
	Temperature     float64         `json:"temperature,omitempty"`
	MaxOutputTokens int             `json:"max_output_tokens,omitempty"`
	Instructions    string          `json:"instructions,omitempty"`
}

type responsesResponse struct {
	Model  string `json:"model"`
	Output []struct {
		Type      string `json:"type"`
		CallID    string `json:"call_id"`
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
		Content   []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"output"`
	OutputText string `json:"output_text"`
	Usage      struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
		TotalTokens  int `json:"total_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (c *responsesClient) Chat(ctx context.Context, req Request) (Response, error) {
	system, rest := splitSystem(req.Messages)
	input := make([]responsesItem, 0, len(rest))
	for _, m := range rest {
		switch m.Role {
		case RoleTool:
			input = append(input, responsesItem{
				Type: "function_call_output", CallID: m.ToolCallID, Output: m.Content,
			})
		case RoleAssistant:
			if strings.TrimSpace(m.Content) != "" {
				input = append(input, responsesItem{
					Role:    "assistant",
					Content: []map[string]any{{"type": "output_text", "text": m.Content}},
				})
			}
			for _, call := range m.ToolCalls {
				input = append(input, responsesItem{
					Type: "function_call", CallID: call.ID,
					Name: call.Function.Name, Arguments: call.Function.Arguments,
				})
			}
		default:
			input = append(input, responsesItem{
				Role:    "user",
				Content: []map[string]any{{"type": "input_text", "text": m.Content}},
			})
		}
	}
	tools := make([]responsesTool, 0, len(req.Tools))
	for _, tool := range req.Tools {
		tools = append(tools, responsesTool{
			Type: "function", Name: tool.Function.Name,
			Description: tool.Function.Description, Parameters: tool.Function.Parameters,
		})
	}
	body, err := json.Marshal(responsesRequest{
		Model: c.cfg.model, Input: input, Tools: tools, Instructions: system,
		Temperature: req.Temperature, MaxOutputTokens: c.cfg.maxTokens(req),
	})
	if err != nil {
		return Response{}, err
	}
	raw, err := c.cfg.postJSON(ctx, c.cfg.baseURL+"/responses", body, map[string]string{
		"Authorization": "Bearer " + c.cfg.apiKey,
	})
	if err != nil {
		return Response{}, err
	}
	var decoded responsesResponse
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
			TotalTokens: decoded.Usage.TotalTokens,
		},
	}
	var text strings.Builder
	for _, item := range decoded.Output {
		switch item.Type {
		case "function_call":
			out.ToolCalls = append(out.ToolCalls, newToolCall(item.CallID, item.Name, item.Arguments))
		case "message":
			for _, part := range item.Content {
				if part.Type == "output_text" {
					text.WriteString(part.Text)
				}
			}
		}
	}
	out.Content = text.String()
	if out.Content == "" {
		out.Content = decoded.OutputText
	}
	return out, nil
}

// newToolCall builds the shared tool-call shape. The type field is fixed to
// "function" because the rest of the service keys off it.
func newToolCall(id, name, arguments string) ToolCall {
	call := ToolCall{ID: id, Type: "function"}
	call.Function.Name = name
	call.Function.Arguments = arguments
	return call
}
