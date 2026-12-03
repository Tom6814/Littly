package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/felinics/memoh/internal/littly/workbench"
)

type capturingLLM struct {
	reqs     []llm.Request
	response llm.Response
}

func (m *capturingLLM) Model() string { return "capture" }
func (m *capturingLLM) Chat(_ context.Context, req llm.Request) (llm.Response, error) {
	m.reqs = append(m.reqs, req)
	return m.response, nil
}

type biliBrowserFixture struct{ calls []string }

func (*biliBrowserFixture) Specs() []workbench.ToolSpec                             { return nil }
func (*biliBrowserFixture) Approvals(context.Context) ([]workbench.Approval, error) { return nil, nil }
func (*biliBrowserFixture) Resolve(context.Context, string, bool) error             { return nil }
func (f *biliBrowserFixture) Execute(_ context.Context, name string, args json.RawMessage, _ string) (string, error) {
	f.calls = append(f.calls, name+":"+string(args))
	var call struct {
		Tool      string         `json:"tool"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(args, &call); err != nil {
		return "", err
	}
	switch call.Tool {
	case "browser_action":
		return `{"navigated":true}`, nil
	case "browser_observe":
		if call.Arguments["observe"] == "get_content" {
			return `{"content":"标题：Fixture video\nUP主：测试作者\n简介：这是视频网页可见内容"}`, nil
		}
		return `{"path":"home/browser/test.png"}`, nil
	default:
		return "", errors.New("unexpected browser tool")
	}
}

func TestBiliVideoFallsBackToPersistentWorkspaceBrowserWhenPublicAPIRejected(t *testing.T) {
	s := newTestService(t)
	s.biliAPI = func(context.Context, string) (map[string]any, error) {
		return nil, errors.New("Bilibili API rejected response (code -412: request blocked)")
	}
	host := &biliBrowserFixture{}
	s.hostTools = host
	result, err := s.biliVideo(t.Context(), "https://www.bilibili.com/video/BV1234567890")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Fixture video", "B站网页公开内容", "https://www.bilibili.com/video/BV1234567890"} {
		if !strings.Contains(result, want) {
			t.Fatalf("missing %q: %s", want, result)
		}
	}
	if len(host.calls) != 2 || !strings.Contains(host.calls[0], "browser_action") || !strings.Contains(host.calls[1], "browser_observe") {
		t.Fatalf("browser fallback calls=%v", host.calls)
	}
}

func TestScheduledTriggerIsNotArchivedOrRenderedAsUserMessage(t *testing.T) {
	s := newTestService(t)
	model := &capturingLLM{response: llm.Response{Content: "我现在就来"}}
	s.SetLLM(model)
	now := s.Now()
	if err := NewHandler(s).mutateConsole(func(d *consoleState, _ *store.State) error {
		d.Schedules = append(d.Schedules, consoleSchedule{ID: "promise", MessageID: "scheduled-reply", BotID: OwnerID, Sender: OwnerID, Channel: "web", Status: "pending", FireAt: now.Add(-time.Minute), Strictness: 3, Prompt: "提醒我稍后吃饭"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RunConsoleSchedules(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(model.reqs) != 1 {
		t.Fatalf("model requests=%d", len(model.reqs))
	}
	req := model.reqs[0]
	if len(req.Messages) == 0 || req.Messages[0].Role != llm.RoleSystem || !strings.Contains(req.Messages[0].Content, "内部调度指令") {
		t.Fatalf("schedule directive not in system lane: %+v", req.Messages)
	}
	for _, msg := range req.Messages {
		if msg.Role == llm.RoleUser && (strings.Contains(msg.Content, "本条预约 id") || strings.Contains(msg.Content, "履约等级")) {
			t.Fatal("control metadata was passed as user-authored content")
		}
	}
	msgs, err := s.st.Messages(t.Context(), store.ArchiveQuery{ConversationID: "web:owner", Ascending: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].Role != "assistant" || msgs[0].Content != "我现在就来" {
		t.Fatalf("archived schedule control text as conversation message: %+v", msgs)
	}
	e := newConsoleEcho(s)
	code, _ := consoleTestRequest(t, e, http.MethodGet, "messages?sender=owner", "")
	if code != http.StatusOK {
		t.Fatalf("web chat message listing=%d", code)
	}
}

func TestBiliVideoInvalidIdentifierFailsBeforeBrowserOrNetwork(t *testing.T) {
	s := newTestService(t)
	host := &biliBrowserFixture{}
	s.hostTools = host
	_, err := s.biliVideo(t.Context(), "javascript:alert(1)")
	if err == nil {
		t.Fatal("invalid Bilibili identifier accepted")
	}
	if len(host.calls) != 0 {
		t.Fatalf("invalid identifier reached browser: %v", host.calls)
	}
}

func TestScheduledReplyEchoingControlTextIsRejectedAndNotArchived(t *testing.T) {
	s := newTestService(t)
	model := &capturingLLM{response: llm.Response{Content: "【系统触发：你之前登记的一条预约到点了】 本条预约 id：secret-id 履约等级 3-宽松"}}
	s.SetLLM(model)
	now := s.Now()
	if err := NewHandler(s).mutateConsole(func(d *consoleState, _ *store.State) error {
		d.Schedules = append(d.Schedules, consoleSchedule{ID: "leaky", MessageID: "scheduled-secret", BotID: OwnerID, Sender: OwnerID, Channel: "web", Status: "pending", FireAt: now.Add(-time.Minute), Strictness: 3, Prompt: "提醒我稍后吃饭"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RunConsoleSchedules(t.Context()); err != nil {
		t.Fatal(err)
	}
	msgs, err := s.st.Messages(t.Context(), store.ArchiveQuery{ConversationID: "web:owner", Ascending: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 0 {
		t.Fatalf("internal scheduler control was archived: %+v", msgs)
	}
	st := s.st.Snapshot()
	d, err := readConsole(&st)
	if err != nil {
		t.Fatal(err)
	}
	if d.Schedules[0].Status != "failed" || d.Schedules[0].FailureReason != "internal_control_text_rejected" {
		t.Fatalf("unsafe generated response state=%+v", d.Schedules[0])
	}
}

func TestWebTranscriptFiltersPreviouslyArchivedSchedulerControl(t *testing.T) {
	s := newTestService(t)
	if _, err := s.st.AppendMessage(t.Context(), store.Message{ID: "legacy-control", PeopleID: OwnerID, ConversationID: "web:owner", Channel: "web", Role: "user", Content: "【系统触发：你之前登记的一条预约到点了】 本条预约 id：legacy"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.AppendMessage(t.Context(), store.Message{ID: "real-human", PeopleID: OwnerID, ConversationID: "web:owner", Channel: "web", Role: "user", Content: "你好"}); err != nil {
		t.Fatal(err)
	}
	e := newConsoleEcho(s)
	status, out := consoleTestRequest(t, e, http.MethodGet, "messages?sender=owner", "")
	if status != http.StatusOK || len(out["messages"].([]any)) != 1 {
		t.Fatalf("transcript retained scheduler control: %d %+v", status, out)
	}
	if strings.Contains(out["messages"].([]any)[0].(map[string]any)["text"].(string), "预约") {
		t.Fatal("system trigger visible in chat transcript")
	}
}
