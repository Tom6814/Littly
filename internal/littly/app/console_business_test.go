package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func TestConsoleMailSecretsDryRunAndInvalidConfiguration(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).RegisterConsole(e)
	code, _ := consoleTestRequest(t, e, "PUT", "mail/account", `{"address":"person@example.com","imapHost":"imap.example.com","imapPort":993,"imapSecure":true,"smtpHost":"smtp.example.com","smtpPort":465,"smtpSecure":true,"password":"secret-value"}`)
	if code != 200 {
		t.Fatal(code)
	}
	_, out := consoleTestRequest(t, e, "GET", "mail/status", "")
	b, _ := json.Marshal(out)
	if bytes.Contains(b, []byte("secret-value")) || out["configured"] != true {
		t.Fatalf("status %#v", out)
	}
	code, out = consoleTestRequest(t, e, "POST", "mail/cmd", `{"command":"send","params":{"to":"friend@example.com","subject":"Hello","text":"body"}}`)
	if code != 200 || out["dryRun"] != true {
		t.Fatalf("write gate %d %#v", code, out)
	}
	code, _ = consoleTestRequest(t, e, "POST", "mail/cmd", `{"command":"send","params":{"to":"friend@example.com","subject":"Hello\r\nBcc: other@example.com","text":"body"}}`)
	if code != 400 {
		t.Fatal(code)
	}
	code, _ = consoleTestRequest(t, e, "PUT", "mail/account", `{"smtpPort":0}`)
	if code != 400 {
		t.Fatal(code)
	}
	code, _ = consoleTestRequest(t, e, "DELETE", "mail/account", "")
	if code != 200 {
		t.Fatal(code)
	}
	_, out = consoleTestRequest(t, e, "GET", "mail/status", "")
	if out["configured"] != false {
		t.Fatal(out)
	}
}
func TestConsoleMCPRealHandshakeToolsAndInvocation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Test") != "hidden-value" {
			t.Error("missing configured MCP header")
		}
		var req struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if req.ID == nil {
			w.WriteHeader(202)
			return
		}
		var result any
		switch req.Method {
		case "server/discover":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "Method not found"}})
			return
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "fixture", "version": "1"}}
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{"name": "echo", "description": "Echo input", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}}}}
		case "tools/call":
			result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "actual tool result"}}}
		default:
			t.Errorf("unexpected method %s", req.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer server.Close()
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).RegisterConsole(e)
	code, out := consoleTestRequest(t, e, "POST", "mcp/servers", `{"name":"fixture","transport":"streamable-http","url":"`+server.URL+`","headers":{"X-Test":"hidden-value"}}`)
	if code != 200 {
		t.Fatalf("save %d %#v", code, out)
	}
	b, _ := json.Marshal(out)
	if strings.Contains(string(b), "hidden-value") {
		t.Fatal("header exposed")
	}
	code, out = consoleTestRequest(t, e, "POST", "mcp/servers/fixture/test", `{}`)
	if code != 200 || out["toolCount"] != float64(1) {
		t.Fatalf("test %d %#v", code, out)
	}
	text, err := s.ExecuteConsoleTool(context.Background(), "mcp_call", `{"server":"fixture","tool":"echo","arguments":{}}`)
	if err != nil || !strings.Contains(text, "actual tool result") {
		t.Fatalf("call %s %v", text, err)
	}
}
func TestConsoleGrowthRequiresEvidenceAndExplicitApproval(t *testing.T) {
	s := newTestService(t)
	h := NewHandler(s)
	e := echo.New()
	h.RegisterConsole(e)
	if err := s.st.Mutate(func(st *store.State) error {
		st.Memories = append(st.Memories, store.Memory{ID: "evidence-1", Title: "Learned a topic", Body: "Read a book"}, store.Memory{ID: "evidence-2", Title: "Learned another topic", Body: "Read another book"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	from := s.Config().Person.Traits["curiosity"]
	s.SetLLM(&fakeLLM{responses: []llm.Response{{Content: `{"summary":"Reading encouraged curiosity","changes":[{"name":"curiosity","from":70,"to":71,"reason":"Read a book","evidenceIds":["evidence-1","evidence-2"]}]}`}}})
	code, out := consoleTestRequest(t, e, "POST", "growth", `{"action":"evaluate"}`)
	if code != 200 {
		t.Fatalf("evaluate %d %#v", code, out)
	}
	if s.Config().Person.Traits["curiosity"] != from {
		t.Fatal("proposal silently applied")
	}
	id := out["proposal"].(map[string]any)["id"].(string)
	code, _ = consoleTestRequest(t, e, "POST", "growth/proposals/"+id, `{"decision":"approve"}`)
	if code != 200 || s.Config().Person.Traits["curiosity"] != 71 {
		t.Fatal(code)
	}
	code, _ = consoleTestRequest(t, e, "POST", "growth/proposals/"+id, `{"decision":"approve"}`)
	if code != 409 {
		t.Fatal("approval replay accepted", code)
	}
	code, _ = consoleTestRequest(t, e, "POST", "growth", `{"action":"rollback","version":1}`)
	if code != 200 || s.Config().Person.Traits["curiosity"] != from {
		t.Fatal("rollback failed", code)
	}
	_ = time.Second
}
