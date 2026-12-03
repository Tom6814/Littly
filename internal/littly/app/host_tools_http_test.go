package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/felinics/memoh/internal/littly/workbench"
	"github.com/labstack/echo/v4"
)

type hostToolFixture struct {
	calls     []string
	decisions []bool
}

func (*hostToolFixture) Specs() []workbench.ToolSpec {
	return []workbench.ToolSpec{{Name: "mcp_manage", Parameters: map[string]any{"type": "object"}}}
}
func (f *hostToolFixture) Execute(_ context.Context, name string, _ json.RawMessage, mode string) (string, error) {
	f.calls = append(f.calls, name+":"+mode)
	return `{"ok":true}`, nil
}
func (*hostToolFixture) Approvals(context.Context) ([]workbench.Approval, error) {
	return []workbench.Approval{{ID: "native-request", Tool: "mcp_manage", Status: "pending"}}, nil
}
func (f *hostToolFixture) Resolve(_ context.Context, _ string, allow bool) error {
	f.decisions = append(f.decisions, allow)
	return nil
}

func TestHostMCPToolsKeepOwnerAndBackgroundBoundaries(t *testing.T) {
	s := newTestService(t)
	host := &hostToolFixture{}
	s.hostTools = host
	found := false
	for _, tool := range s.ConsoleToolSpecs() {
		if tool.Function.Name == "mcp_manage" {
			found = true
		}
		if tool.Function.Name == "mcp_call" {
			t.Fatal("legacy MCP executor advertised in host mode")
		}
	}
	if !found {
		t.Fatal("native manager missing")
	}
	for _, id := range []string{"alice", "bob"} {
		if _, err := s.execToolScope(t.Context(), "mcp_manage", `{"action":"list"}`, &TurnScope{ActorID: id, AudienceID: id}); err == nil {
			t.Fatal("contact received management access")
		}
	}
	for _, tool := range []string{"app_search", "app_manage", "host_runtime_tools"} {
		if _, err := s.execToolScope(t.Context(), tool, `{"action":"list"}`, &TurnScope{ActorID: "alice", AudienceID: "alice"}); err == nil {
			t.Fatalf("contact received host capability %s", tool)
		}
	}
	if len(host.calls) != 0 {
		t.Fatal("unauthorized call reached host")
	}
	if _, err := s.execToolScope(t.Context(), "mcp_manage", `{"action":"list"}`, &TurnScope{ActorID: OwnerID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.execToolScope(t.Context(), "mcp_manage", `{"action":"list"}`, &TurnScope{ActorID: AgentSelfID, Internal: true}); err != nil {
		t.Fatal(err)
	}
	if len(host.calls) != 2 || host.calls[0] != "mcp_manage:interactive" || host.calls[1] != "mcp_manage:background" {
		t.Fatalf("execution modes=%v", host.calls)
	}
	if _, err := s.ExecuteConsoleTool(t.Context(), "mcp_call", `{}`); err == nil {
		t.Fatal("server still allowed legacy execution authority")
	}
}
func TestHostApprovalPanelRequiresOwnerAuthentication(t *testing.T) {
	s := newTestService(t)
	host := &hostToolFixture{}
	s.hostTools = host
	e := echo.New()
	NewHandler(s).Register(e)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/littly/api/host/approvals", nil))
	if rec.Code != 401 {
		t.Fatalf("approval list accessible without auth: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodGet, "/littly/api/host/approvals", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "native-request") {
		t.Fatalf("native approval missing: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodPost, "/littly/api/host/approvals/native-request", strings.NewReader(`{"approve":false}`)))
	if rec.Code != 200 || len(host.decisions) != 1 || host.decisions[0] {
		t.Fatalf("deny failed: %d %v", rec.Code, host.decisions)
	}
}
