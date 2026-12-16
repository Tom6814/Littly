package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// googleClient speaks the Gemini generateContent API.
//
// Differences that matter: the model name is part of the URL, the key is a query
// parameter, the system prompt is a separate instruction object, roles are
// user/model rather than user/assistant, and tool calls carry no id at all — the
// result is matched by function name. The client therefore keeps the
// call-id → name mapping while it builds one request, and synthesises ids when it
// reads the answer so the rest of the service sees the same shape as every other
// provider.
type googleClient struct{ cfg wireConfig }

func (c *googleClient) Model() string { return c.cfg.model }

type googleRequest struct {
	SystemInstruction *googleContent   `json:"systemInstruction,omitempty"`
	Contents          []googleContent  `json:"contents"`
	Tools             []googleTool     `json:"tools,omitempty"`
	GenerationConfig  *googleGenConfig `json:"generationConfig,omitempty"`
}

type googleContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []googlePart `json:"parts"`
}

type googlePart struct {
	Text             string                  `json:"text,omitempty"`
	FunctionCall     *googleFunctionCall     `json:"functionCall,omitempty"`
	FunctionResponse *googleFunctionResponse `json:"functionResponse,omitempty"`
}

type googleFunctionCall struct {
	Name string         `json:"name"`
	Args map[string]any `json:"args,omitempty"`
}

type googleFunctionResponse struct {
	Name     string         `json:"name"`
	Response map[string]any `json:"response"`
}

type googleTool struct {
	FunctionDeclarations []googleFunctionDecl `json:"functionDeclarations"`
}

type googleFunctionDecl struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

type googleGenConfig struct {
	Temperature     float64 `json:"temperature,omitempty"`
	MaxOutputTokens int     `json:"maxOutputTokens,omitempty"`
}

type googleResponse struct {
	Candidates []struct {
		Content struct {
			Role  string       `json:"role"`
			Parts []googlePart `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	UsageMetadata struct {
		PromptTokenCount     int `json:"promptTokenCount"`
		CandidatesTokenCount int `json:"candidatesTokenCount"`
		TotalTokenCount      int `json:"totalTokenCount"`
	} `json:"usageMetadata"`
	Error *struct {
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error"`
}

func (c *googleClient) Chat(ctx context.Context, req Request) (Response, error) {
	system, rest := splitSystem(req.Messages)
	// Gemini matches a function response by name, so the call id has to be
	// resolved while both sides of the conversation are in hand.
	names := map[string]string{}
	for _, m := range req.Messages {
		for _, call := range m.ToolCalls {
			if call.ID != "" {
				names[call.ID] = call.Function.Name
			}
		}
	}
	contents := make([]googleContent, 0, len(rest))
	for _, m := range rest {
		switch m.Role {
		case RoleTool:
			name := names[m.ToolCallID]
			if name == "" {
				name = m.Name
			}
			if name == "" {
				// Without a name the provider cannot route the result. Skipping
				// it would silently drop the tool output, so the caller is told.
				return Response{}, fmt.Errorf("google: tool result %q has no function name", m.ToolCallID)
			}
			contents = append(contents, googleContent{
				Role: "user",
				Parts: []googlePart{{FunctionResponse: &googleFunctionResponse{
					Name: name, Response: map[string]any{"result": m.Content},
				}}},
			})
		case RoleAssistant:
			parts := []googlePart{}
			if strings.TrimSpace(m.Content) != "" {
				parts = append(parts, googlePart{Text: m.Content})
			}
			for _, call := range m.ToolCalls {
				parts = append(parts, googlePart{FunctionCall: &googleFunctionCall{
					Name: call.Function.Name, Args: jsonObjectOrEmpty(call.Function.Arguments),
				}})
			}
			if len(parts) == 0 {
				continue
			}
			contents = append(contents, googleContent{Role: "model", Parts: parts})
		default:
			contents = append(contents, googleContent{
				Role: "user", Parts: []googlePart{{Text: m.Content}},
			})
		}
	}
	var tools []googleTool
	if len(req.Tools) > 0 {
		decls := make([]googleFunctionDecl, 0, len(req.Tools))
		for _, tool := range req.Tools {
			decls = append(decls, googleFunctionDecl{
				Name: tool.Function.Name, Description: tool.Function.Description,
				// Gemini accepts a JSON-Schema subset and rejects
				// additionalProperties.
				Parameters: schemaForProvider(tool.Function.Parameters, "additionalProperties", "$schema"),
			})
		}
		tools = []googleTool{{FunctionDeclarations: decls}}
	}
	body := googleRequest{
		Contents: contents, Tools: tools,
		GenerationConfig: &googleGenConfig{Temperature: req.Temperature, MaxOutputTokens: c.cfg.maxTokens(req)},
	}
	if strings.TrimSpace(system) != "" {
		body.SystemInstruction = &googleContent{Parts: []googlePart{{Text: system}}}
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return Response{}, err
	}
	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent?key=%s",
		c.cfg.baseURL, url.PathEscape(c.cfg.model), url.QueryEscape(c.cfg.apiKey))
	raw, err := c.cfg.postJSON(ctx, endpoint, encoded, nil)
	if err != nil {
		return Response{}, err
	}
	var decoded googleResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return Response{}, fmt.Errorf("llm decode: %w", err)
	}
	if decoded.Error != nil {
		return Response{}, fmt.Errorf("llm error: %s", decoded.Error.Message)
	}
	if len(decoded.Candidates) == 0 {
		return Response{}, fmt.Errorf("llm returned no candidates")
	}
	out := Response{
		Model: c.cfg.model,
		Usage: Usage{
			PromptTokens:     decoded.UsageMetadata.PromptTokenCount,
			CompletionTokens: decoded.UsageMetadata.CandidatesTokenCount,
			TotalTokens:      decoded.UsageMetadata.TotalTokenCount,
		},
	}
	var text strings.Builder
	callIndex := 0
	for _, part := range decoded.Candidates[0].Content.Parts {
		if part.Text != "" {
			text.WriteString(part.Text)
		}
		if part.FunctionCall != nil {
			callIndex++
			args, _ := json.Marshal(part.FunctionCall.Args)
			// Gemini returns no call id; a deterministic one keeps the
			// tool_use → tool_result correlation stable inside the turn.
			id := fmt.Sprintf("gcall_%d_%s", callIndex, part.FunctionCall.Name)
			out.ToolCalls = append(out.ToolCalls, newToolCall(id, part.FunctionCall.Name, string(args)))
		}
	}
	out.Content = text.String()
	return out, nil
}
