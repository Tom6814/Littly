package managedwork

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	approval "github.com/felinics/memoh/internal/agent/decision/approval"
	tools "github.com/felinics/memoh/internal/agent/tool"
	"github.com/felinics/memoh/internal/mcp"
)

type nativeConnections struct {
	tools.CapabilityConnections
	mu      sync.Mutex
	created []mcp.Connection
}

func (c *nativeConnections) Create(_ context.Context, bot string, req mcp.UpsertRequest) (mcp.Connection, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	item := mcp.Connection{ID: "connection", BotID: bot, Name: req.Name, Config: map[string]any{"url": req.URL}}
	c.created = append(c.created, item)
	return item, nil
}
func (c *nativeConnections) ListByBot(_ context.Context, bot string) ([]mcp.Connection, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]mcp.Connection{}, c.created...), nil
}

type nativeOAuth struct{ tools.CapabilityOAuth }

func (nativeOAuth) GetStatus(context.Context, string) (*mcp.OAuthStatus, error) {
	return &mcp.OAuthStatus{}, nil
}

type nativeApproval struct {
	mu       sync.Mutex
	request  approval.Request
	pending  chan struct{}
	decision chan struct{}
	once     sync.Once
}

func (*nativeApproval) EvaluatePolicy(context.Context, approval.CreatePendingInput) (approval.Evaluation, error) {
	return approval.Evaluation{Decision: approval.DecisionNeedsApproval}, nil
}
func (a *nativeApproval) CreatePending(_ context.Context, in approval.CreatePendingInput) (approval.Request, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.request = approval.Request{ID: "pending", BotID: in.BotID, SessionID: in.SessionID, ToolName: in.ToolName, ToolInput: in.ToolInput.(map[string]any), Status: approval.StatusPending}
	select {
	case a.pending <- struct{}{}:
	default:
	}
	return a.request, nil
}
func (a *nativeApproval) Get(context.Context, string) (approval.Request, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.request, nil
}
func (a *nativeApproval) ListBySession(context.Context, string, string) ([]approval.Request, error) {
	r, _ := a.Get(context.Background(), "")
	if r.ID == "" {
		return nil, nil
	}
	return []approval.Request{r}, nil
}
func (a *nativeApproval) finish(status string) (approval.Request, error) {
	a.mu.Lock()
	a.request.Status = status
	r := a.request
	a.mu.Unlock()
	a.once.Do(func() { close(a.decision) })
	return r, nil
}
func (a *nativeApproval) Approve(context.Context, string, string, string) (approval.Request, error) {
	return a.finish(approval.StatusApproved)
}
func (a *nativeApproval) Reject(context.Context, string, string, string) (approval.Request, error) {
	return a.finish(approval.StatusRejected)
}
func (a *nativeApproval) Cancel(context.Context, string, string) (approval.Request, error) {
	return a.finish(approval.StatusCancelled)
}
func (a *nativeApproval) WaitForDecision(ctx context.Context, _ string) (approval.Request, error) {
	select {
	case <-ctx.Done():
		return approval.Request{}, ctx.Err()
	case <-a.decision:
		return a.Get(ctx, "")
	}
}
func (*nativeApproval) RegisterWaiter(string) func() { return func() {} }

type nativeSource struct{ bot string }

func (s *nativeSource) ListTools(_ context.Context, session mcp.ToolSessionContext) ([]mcp.ToolDescriptor, error) {
	if session.BotID != s.bot {
		return nil, fmt.Errorf("wrong MCP workspace")
	}
	return []mcp.ToolDescriptor{{Name: "fixture_echo", InputSchema: map[string]any{"type": "object"}}}, nil
}
func (s *nativeSource) CallTool(_ context.Context, session mcp.ToolSessionContext, name string, args map[string]any) (map[string]any, error) {
	if session.BotID != s.bot {
		return nil, fmt.Errorf("wrong MCP workspace")
	}
	return mcp.BuildToolSuccessResult(map[string]any{"value": args["value"], "workspace": session.BotID}), nil
}

func TestNativeMCPCreateWaitsForMemohApprovalThenCallsSameWorkspace(t *testing.T) {
	for _, allow := range []bool{true, false} {
		t.Run(fmt.Sprint(allow), func(t *testing.T) {
			conns := &nativeConnections{}
			decisions := &nativeApproval{pending: make(chan struct{}, 1), decision: make(chan struct{})}
			log := slog.New(slog.NewTextHandler(io.Discard, nil))
			provider := tools.NewCapabilityProvider(log, tools.CapabilityOptions{Connections: conns, OAuth: nativeOAuth{}, Approval: decisions, Access: func(_ context.Context, identity, bot string, _ bool) error {
				if identity != "owner-user" || bot != "littly-bot" {
					return fmt.Errorf("wrong identity")
				}
				return nil
			}, Probe: func(context.Context, string, mcp.Connection) ([]mcp.ToolDescriptor, error) { return nil, nil }})
			adapter := NewTools([]tools.ToolProvider{provider, tools.NewFederationProvider(log, &nativeSource{bot: "littly-bot"})}, func(context.Context) (tools.SessionContext, error) {
				return tools.SessionContext{BotID: "littly-bot", SessionID: "littly-session", UserID: "owner-user", ChannelIdentityID: "owner-user"}, nil
			}, decisions)
			found := false
			for _, s := range adapter.Specs() {
				if s.Name == "mcp_manage" {
					found = true
				}
			}
			if !found {
				t.Fatal("native manager absent from Littly specs")
			}
			done := make(chan string, 1)
			go func() {
				out, err := adapter.Execute(t.Context(), "mcp_manage", json.RawMessage(`{"action":"create","name":"fixture","url":"https://fixture.test/mcp"}`), "interactive")
				if err != nil {
					done <- err.Error()
				} else {
					done <- out
				}
			}()
			select {
			case <-decisions.pending:
			case <-time.After(3 * time.Second):
				t.Fatal("no native approval created")
			}
			conns.mu.Lock()
			before := len(conns.created)
			conns.mu.Unlock()
			if before != 0 {
				t.Fatal("MCP created before approval")
			}
			rows, err := adapter.Approvals(t.Context())
			if err != nil || len(rows) != 1 || rows[0].Input["url"] != "https://fixture.test/mcp" {
				t.Fatalf("approval panel lost exact target: %+v %v", rows, err)
			}
			if err := adapter.Resolve(t.Context(), "pending", allow); err != nil {
				t.Fatal(err)
			}
			select {
			case output := <-done:
				if allow && !strings.Contains(output, "fixture") {
					t.Fatal(output)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("approval did not resume original call")
			}
			conns.mu.Lock()
			after := len(conns.created)
			conns.mu.Unlock()
			want := 0
			if allow {
				want = 1
			}
			if after != want {
				t.Fatalf("creates=%d want=%d", after, want)
			}
			listing, err := adapter.Execute(t.Context(), "host_mcp_tools", json.RawMessage(`{"action":"list"}`), "interactive")
			if err != nil || !strings.Contains(listing, "fixture_echo") {
				t.Fatalf("MCP listing=%s err=%v", listing, err)
			}
			output, err := adapter.Execute(t.Context(), "host_mcp_tools", json.RawMessage(`{"action":"call","tool":"fixture_echo","arguments":{"value":"roundtrip"}}`), "interactive")
			if err != nil || !strings.Contains(output, "roundtrip") || !strings.Contains(output, "littly-bot") {
				t.Fatalf("MCP call=%s err=%v", output, err)
			}
		})
	}
}

func TestNativeMCPBackgroundDoesNotInventApproval(t *testing.T) {
	conns := &nativeConnections{}
	decisions := &nativeApproval{pending: make(chan struct{}, 1), decision: make(chan struct{})}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	provider := tools.NewCapabilityProvider(log, tools.CapabilityOptions{Connections: conns, OAuth: nativeOAuth{}, Approval: decisions, Access: func(context.Context, string, string, bool) error { return nil }, Probe: func(context.Context, string, mcp.Connection) ([]mcp.ToolDescriptor, error) { return nil, nil }})
	adapter := NewTools([]tools.ToolProvider{provider}, func(context.Context) (tools.SessionContext, error) {
		return tools.SessionContext{BotID: "littly-bot", SessionID: "littly-session", UserID: "owner-user", ChannelIdentityID: "owner-user"}, nil
	}, decisions)
	output, err := adapter.Execute(t.Context(), "mcp_manage", json.RawMessage(`{"action":"create","name":"background","url":"https://fixture.test/mcp"}`), "background")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, `"ok":false`) || len(conns.created) != 0 {
		t.Fatalf("background bypassed native approval: output=%s creates=%d", output, len(conns.created))
	}
	req, _ := decisions.Get(t.Context(), "")
	if req.Status != approval.StatusRejected {
		t.Fatalf("detached approval left pending: %+v", req)
	}
	decisions.mu.Lock()
	decisions.request.BotID = "another-bot"
	decisions.mu.Unlock()
	if err := adapter.Resolve(t.Context(), "pending", true); err == nil {
		t.Fatal("foreign workspace approval accepted")
	}
}
