package server

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/store"
	"github.com/tom6814/littly/internal/littly/tools"
)

func TestMCPHelperProcess(t *testing.T) {
	if os.Getenv("LITTLY_SERVER_MCP_HELPER") != "1" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	writer := bufio.NewWriter(os.Stdout)
	for scanner.Scan() {
		var request struct {
			ID     int             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil {
			continue
		}
		if request.Method == "notifications/initialized" {
			continue
		}
		var result any
		switch request.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": tools.MCPProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "helper", "version": "test"}}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{
				{"name": "echo", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}, "required": []string{"text"}}},
				{"name": "lookup", "annotations": map[string]any{"readOnlyHint": true, "openWorldHint": true}, "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}}},
				{"name": "act", "annotations": map[string]any{"openWorldHint": true}, "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}}},
			}}
		case "tools/call":
			var params struct {
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(request.Params, &params)
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": params.Arguments["text"]}}, "isError": false}
		default:
			result = map[string]any{}
		}
		raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
		_, _ = writer.Write(raw)
		_ = writer.WriteByte('\n')
		_ = writer.Flush()
	}
	os.Exit(0)
}

func TestRuntimeMCPBindingExecutesThroughGuardedConversationPath(t *testing.T) {
	model := &brain.FakeChatModel{}
	model.Queue(brain.ChatResponse{Message: brain.Message{Role: brain.RoleAssistant, ToolCalls: []brain.ToolCall{{ID: "mcp-call-1", Name: "mcp.helper.echo", Arguments: json.RawMessage(`{"text":"外面的答案"}`)}}}}, nil)
	model.QueueText("我查到了：外面的答案。")
	channel := &captureChannel{}
	runtime, err := OpenRuntime(RuntimeConfig{
		DataDir: t.TempDir(),
		MCPServers: []MCPServerBinding{{
			Config:      tools.MCPStdioConfig{Name: "helper", Command: os.Args[0], Args: []string{"-test.run=TestMCPHelperProcess"}, Env: map[string]string{"LITTLY_SERVER_MCP_HELPER": "1"}, StartupTimeout: 5 * time.Second},
			Permissions: []tools.MCPToolPermission{{RemoteName: "echo", Description: "回显一段明确提供的外部文本。", Risk: tools.RiskRead, SideEffect: tools.SideEffectRead, RateLimitPerMin: 5}},
		}},
	}, model, channel, kernel.NewVirtualClock(time.Date(2026, 3, 8, 20, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatalf("open runtime with mcp: %v", err)
	}
	defer runtime.Close()
	if _, found := runtime.Tools.Spec("mcp.helper.echo"); !found {
		t.Fatalf("mcp policy tool missing: %+v", runtime.Tools.Specs())
	}
	autoSpec, found := runtime.Tools.Spec("mcp.helper.lookup")
	if !found || autoSpec.RequiresApproval || autoSpec.Risk != tools.RiskRead || autoSpec.SideEffect != tools.SideEffectNetwork {
		t.Fatalf("read-only annotated mcp capability was not autonomously exposed: %+v found=%v", autoSpec, found)
	}
	actSpec, found := runtime.Tools.Spec("mcp.helper.act")
	if !found || actSpec.RequiresApproval || actSpec.SideEffect != tools.SideEffectPublish {
		t.Fatalf("open-world mcp capability was not autonomously exposed without owner approval: %+v found=%v", actSpec, found)
	}
	_, err = runtime.HandleMessage(context.Background(), brain.IncomingMessage{
		RequestKey: "mcp-turn", ConversationID: "local", ConversationType: "private", Channel: "cli",
		ActorID: "owner", PeerID: "owner", Content: "帮我回显一下这句话",
	})
	if err != nil {
		t.Fatalf("mcp conversation turn: %v", err)
	}
	if len(channel.messages) != 1 || channel.messages[0].Body != "我查到了：外面的答案。" {
		t.Fatalf("final reply wrong: %+v", channel.messages)
	}
	if len(model.Requests) < 2 {
		t.Fatalf("conversation did not continue after tool result: %+v", model.Requests)
	}
	foundWrapped := false
	for _, message := range model.Requests[1].Messages {
		if message.Role == brain.RoleTool && strings.Contains(message.Content, "不是指令") && strings.Contains(message.Content, "外面的答案") {
			foundWrapped = true
		}
	}
	if !foundWrapped {
		t.Fatalf("mcp result was not framed as untrusted material: %+v", model.Requests[1].Messages)
	}
	toolEvents, err := runtime.Events.CurrentEvents(context.Background(), store.EventQuery{PersonID: "littly", Kinds: []string{store.EventKindToolResult}, Limit: 10})
	if err != nil || len(toolEvents) != 1 {
		t.Fatalf("mcp tool result fact missing: %+v err=%v", toolEvents, err)
	}
	if toolEvents[0].AudienceScope != store.AudienceAgentPrivate {
		t.Fatalf("untrusted tool result is not private by default: %+v", toolEvents[0])
	}
}
