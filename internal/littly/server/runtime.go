// Package server composes the v3 domain core into a runnable local runtime.
// It owns infrastructure wiring only; policy stays in the domain packages.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/felinics/memoh/internal/littly/brain"
	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/life"
	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/memory"
	"github.com/felinics/memoh/internal/littly/persona"
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/felinics/memoh/internal/littly/tools"
)

type RuntimeConfig struct {
	DataDir    string
	InstanceID string
	Identity   brain.StaticIdentity
}

type Runtime struct {
	Events       store.EventStore
	Projections  memory.ProjectionStore
	Persona      persona.Store
	Conversation *brain.ConversationService
	Now          *persona.NowService
	Tools        *tools.Registry
	Clock        kernel.Clock

	closers []interface{ Close() error }
}

func OpenRuntime(config RuntimeConfig, model brain.ChatModel, channel brain.Channel, clock kernel.Clock) (*Runtime, error) {
	if config.DataDir == "" {
		config.DataDir = filepath.Join(os.TempDir(), "littly-v3")
	}
	if config.InstanceID == "" {
		config.InstanceID = "littly"
	}
	if clock == nil {
		clock = kernel.RealClock{}
	}
	if err := os.MkdirAll(config.DataDir, 0o700); err != nil {
		return nil, err
	}
	events, err := store.OpenSQLiteEventStore(filepath.Join(config.DataDir, "events.db"))
	if err != nil {
		return nil, err
	}
	projections, err := memory.OpenSQLiteProjectionStore(filepath.Join(config.DataDir, "memory.db"))
	if err != nil {
		_ = events.Close()
		return nil, err
	}
	personaStore, err := persona.OpenSQLiteStore(filepath.Join(config.DataDir, "persona.db"))
	if err != nil {
		_ = events.Close()
		_ = projections.Close()
		return nil, err
	}
	nowService := persona.NewNowService(personaStore, clock, config.InstanceID)
	registry := tools.NewRegistry()
	if err := registry.Register(nowToolSpec()); err != nil {
		return nil, err
	}
	executor := tools.NewGuardedExecutor(registry, func(ctx context.Context, call tools.Call) (tools.Result, error) {
		if call.Name == "update_now" {
			return runUpdateNow(ctx, nowService, call.Arguments)
		}
		return tools.Result{OK: false, ErrorClass: tools.ToolErrorUnknown, ErrorMessage: "unknown tool"}, nil
	}, nil, clock)
	recaller := memory.NewHybridRecaller(memory.NewProjectionRecaller(projections, clock), memory.NewLexicalRecaller(events))
	conversation := brain.NewConversationService(events, model, brain.NewPromptBuilder(), recaller, executor, nil, registry.Specs(), channel, clock, brain.ConversationConfig{
		InstanceID:      config.InstanceID,
		Identity:        config.Identity,
		MaxContextChars: 16000,
	})
	conversation.SetPersonaStore(personaStore)
	return &Runtime{
		Events: events, Projections: projections, Persona: personaStore,
		Conversation: conversation, Now: nowService, Tools: registry, Clock: clock,
		closers: []interface{ Close() error }{events, projections, personaStore},
	}, nil
}

func (r *Runtime) Close() error {
	var first error
	for _, closer := range r.closers {
		if err := closer.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (r *Runtime) DreamRunner(model brain.ChatModel) *life.DreamRunner {
	return life.NewDreamRunner(r.Events, r.Projections, model, r.Clock)
}

func (r *Runtime) GrowthRunner(model brain.ChatModel) *life.GrowthRunner {
	return life.NewGrowthRunner(r.Events, r.Persona, model, r.Clock)
}

func nowToolSpec() tools.Spec {
	return tools.Spec{
		Name:        "update_now",
		Description: "更新你此刻正在做什么、感受和还没放下的事；只写当前状态，不改记忆",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{
				"doing":{"type":"string"},
				"feeling":{"type":"string"},
				"situation":{"type":"array","items":{"type":"string"}},
				"open_loops":{"type":"array","items":{"type":"string"}},
				"replace_situation":{"type":"boolean"},
				"replace_open_loops":{"type":"boolean"}
			}
		}`),
		Risk: tools.RiskLow, SideEffect: tools.SideEffectWrite, RateLimitPerMin: 6,
	}
}

type nowToolArgs struct {
	Doing            *string  `json:"doing"`
	Feeling          *string  `json:"feeling"`
	Situation        []string `json:"situation"`
	OpenLoops        []string `json:"open_loops"`
	ReplaceSituation bool     `json:"replace_situation"`
	ReplaceOpenLoops bool     `json:"replace_open_loops"`
}

func runUpdateNow(ctx context.Context, service *persona.NowService, raw json.RawMessage) (tools.Result, error) {
	var args nowToolArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return tools.Result{OK: false, ErrorClass: tools.ToolErrorExecution, ErrorMessage: "invalid update_now arguments"}, nil
		}
	}
	state, err := service.UpdateNow(ctx, persona.NowPatch{
		Doing: args.Doing, Feeling: args.Feeling, Situation: args.Situation, OpenLoops: args.OpenLoops,
		ReplaceSituation: args.ReplaceSituation, ReplaceOpenLoops: args.ReplaceOpenLoops,
	})
	if err != nil {
		return tools.Result{OK: false, ErrorClass: tools.ToolErrorExecution, ErrorMessage: err.Error()}, nil
	}
	return tools.Result{OK: true, Content: "现在的状态已经记下了", Data: map[string]any{"now": persona.RenderNow(state)}}, nil
}

// LLMAdapter adapts the existing provider clients to the v3 brain seam. This
// is edge infrastructure; domain packages never import provider protocols.
type LLMAdapter struct {
	Client llm.Client
}

func (a LLMAdapter) Chat(ctx context.Context, req brain.ChatRequest) (brain.ChatResponse, error) {
	if a.Client == nil {
		return brain.ChatResponse{}, fmt.Errorf("nil llm client")
	}
	messages := make([]llm.Message, 0, len(req.Messages))
	for _, message := range req.Messages {
		converted := llm.Message{
			Role: llm.Role(message.Role), Content: message.Content,
			Name: message.Name, ToolCallID: message.ToolCallID,
		}
		for _, call := range message.ToolCalls {
			var legacy llm.ToolCall
			legacy.ID = call.ID
			legacy.Type = "function"
			legacy.Function.Name = call.Name
			legacy.Function.Arguments = string(call.Arguments)
			converted.ToolCalls = append(converted.ToolCalls, legacy)
		}
		messages = append(messages, converted)
	}
	legacyTools := make([]llm.Tool, 0, len(req.Tools))
	for _, schema := range req.Tools {
		parameters := map[string]any{}
		_ = json.Unmarshal(schema.Parameters, &parameters)
		legacyTools = append(legacyTools, llm.Tool{Type: "function", Function: llm.FunctionDef{
			Name: schema.Name, Description: schema.Description, Parameters: parameters,
		}})
	}
	response, err := a.Client.Chat(ctx, llm.Request{Messages: messages, Tools: legacyTools})
	if err != nil {
		return brain.ChatResponse{}, err
	}
	out := brain.ChatResponse{
		Message: brain.Message{Role: brain.RoleAssistant, Content: response.Content},
		Usage: brain.Usage{
			InputTokens: int64(response.Usage.PromptTokens), OutputTokens: int64(response.Usage.CompletionTokens), TotalTokens: int64(response.Usage.TotalTokens),
		},
	}
	for _, call := range response.ToolCalls {
		out.Message.ToolCalls = append(out.Message.ToolCalls, brain.ToolCall{
			ID: call.ID, Name: call.Function.Name, Arguments: json.RawMessage(call.Function.Arguments),
		})
	}
	return out, nil
}
