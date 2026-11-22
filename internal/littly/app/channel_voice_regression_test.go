package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/channel"
	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
)

type callProbe struct {
	requests []llm.Request
	cancel   context.CancelFunc
	fail     error
}

func (f *callProbe) Model() string { return "offline" }
func (f *callProbe) Chat(ctx context.Context, r llm.Request) (llm.Response, error) {
	f.requests = append(f.requests, r)
	if f.cancel != nil {
		f.cancel()
	}
	if f.fail != nil {
		return llm.Response{}, f.fail
	}
	return llm.Response{Content: "电话里直接回答。"}, nil
}
func TestCallTurnImmediateScopedToolsAndCancellation(t *testing.T) {
	s := newTestService(t)
	model := &callProbe{}
	s.SetLLM(model)
	out, err := s.HandleCallTurn(context.Background(), CallTurnInput{Sender: "owner", CallID: "offline", Content: "你好"})
	if err != nil || out.Reply == "" {
		t.Fatalf("turn: %+v %v", out, err)
	}
	if len(model.requests) != 1 || len(model.requests[0].Tools) != 3 {
		t.Fatalf("unexpected call tool chain: %+v", model.requests)
	}
	for _, tool := range model.requests[0].Tools {
		if tool.Function.Name != "recall" && tool.Function.Name != "recall_context" && tool.Function.Name != "end_call" {
			t.Fatal(tool.Function.Name)
		}
	}
	_ = s.st.View(func(st *store.State) error {
		if len(st.Outbox) != 0 {
			t.Fatal("call entered web outbox")
		}
		return nil
	})
	for _, m := range s.allArchiveMessages() {
		if m.ConversationID != "call:offline" {
			t.Fatalf("call leaked: %+v", m)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	model.cancel = cancel
	_, err = s.HandleCallTurn(ctx, CallTurnInput{Sender: "owner", CallID: "cancelled", Content: "late"})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, m := range s.allArchiveMessages() {
		if m.ConversationID == "call:cancelled" {
			t.Fatal("cancelled turn persisted")
		}
	}
}
func TestCallSummaryFailureIsNotSuccessfulPersistence(t *testing.T) {
	s := newTestService(t)
	s.SetLLM(&callProbe{fail: errors.New("summary failed")})
	if err := s.OnCallEnded(context.Background(), 12, []string{"对方: hello"}); err == nil {
		t.Fatal("summary failure swallowed")
	}
	if len(s.allArchiveMessages()) != 0 || len(s.st.Snapshot().Memories) != 0 {
		t.Fatal("partial summary saved")
	}
}
func TestChannelConversationIncludesThreadAndSender(t *testing.T) {
	msg := channel.InboundMessage{BotID: "b", Sender: channel.Identity{SubjectID: "u"}, Conversation: channel.Conversation{ID: "g", ThreadID: "t1"}}
	first := channelConversationID("slack", msg)
	msg.Conversation.ThreadID = "t2"
	if first == channelConversationID("slack", msg) {
		t.Fatal("threads mixed")
	}
	msg.Sender.SubjectID = "other"
	if !strings.Contains(channelConversationID("slack", msg), "other") {
		t.Fatal("sender missing")
	}
}
func TestSnowLumaUnverifiedAndMismatchNeverCreateContacts(t *testing.T) {
	s := newTestService(t)
	c := &SnowLumaClient{accountRef: "100", seen: map[string]time.Time{}}
	event := map[string]any{"post_type": "message", "message_type": "private", "self_id": 100, "user_id": 200, "message_id": 1, "message": "secret"}
	c.handle(s, event)
	c.handle(s, map[string]any{"echo": "login", "data": map[string]any{"user_id": 101}})
	c.handle(s, event)
	if c.status.Connected || c.verified || c.status.LastError != "account_mismatch" {
		t.Fatalf("mismatch accepted: %+v", c.status)
	}
	if _, ok := s.st.FindPersonByChannel("snowluma", "200"); ok {
		t.Fatal("unverified message processed")
	}
}
func TestVoiceSecretMustBeConfigured(t *testing.T) {
	s := newTestService(t)
	t.Setenv("VOICE_TOKEN_SECRET", "")
	token, ttl := s.SignCallToken()
	if token != "" || ttl != 0 {
		t.Fatal("default secret accepted")
	}
}

func TestPendingCallAcceptConsumeAndSignedOpening(t *testing.T) {
	s := newTestService(t)
	s.SetLLM(&callProbe{})
	call, err := s.RequestCall(context.Background(), "想聊聊", "明天的计划")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.PendingCalls()) != 1 {
		t.Fatal("call missing")
	}
	if _, err = s.RequestCall(context.Background(), "another", "topic"); err == nil {
		t.Fatal("duplicate pending accepted")
	}
	if _, _, err = s.SignPendingCallToken(call.ID); err == nil {
		t.Fatal("unaccepted call signed")
	}
	if _, err = s.AcceptCall(call.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AcceptCall(call.ID); err == nil {
		t.Fatal("accepted twice")
	}
	token, ttl, err := s.SignPendingCallToken(call.ID)
	if err != nil || token == "" || ttl == 0 {
		t.Fatalf("token: %v", err)
	}
	if _, err = s.HandleCallTurn(context.Background(), CallTurnInput{Sender: "owner", CallID: call.ID, Content: call.Topic, Opening: true}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.HandleCallTurn(context.Background(), CallTurnInput{Sender: "owner", CallID: call.ID, Content: call.Topic, Opening: true}); err == nil {
		t.Fatal("opening replay accepted")
	}
}
func TestCallReflectionCreatesDeduplicatedMemoryPromiseAndIdempotentCard(t *testing.T) {
	s := newTestService(t)
	s.SetLLM(&fakeLLM{responses: []llm.Response{{Content: `{"memories":[{"content":"计划周末散步","importance":4},{"content":"计划周末散步","importance":4}],"todos":[{"what":"询问散步时间","fireAt":""}]}`}}})
	if err := s.OnCallEndedFor(context.Background(), "finished", 42, []string{"对方: 周末散步吧"}); err != nil {
		t.Fatal(err)
	}
	if err := s.OnCallEndedFor(context.Background(), "finished", 42, []string{"对方: 周末散步吧"}); err != nil {
		t.Fatal(err)
	}
	st := s.st.Snapshot()
	// The same sentence reported twice on one call is one memory, and the
	// repeated end-of-call did not write a second card.
	if len(st.Memories) != 1 || len(s.allArchiveMessages()) != 1 {
		t.Fatalf("not atomic or deduped: %d %d", len(st.Memories), len(s.allArchiveMessages()))
	}
	d, err := readConsole(&st)
	if err != nil {
		t.Fatal(err)
	}
	// No time was given, so no reminder time may be invented. The promise is
	// kept and marked as needing clarification instead.
	if len(d.Schedules) != 0 {
		t.Fatalf("invented a schedule from an unstated time: %+v", d.Schedules)
	}
	pending, _ := s.st.Snapshot().Meta["console.v1"].(map[string]any)["call_promises"].([]any)
	if len(pending) != 1 {
		t.Fatalf("promise lost: %+v", pending)
	}
	row, _ := pending[0].(map[string]any)
	if row["what"] != "询问散步时间" || row["needsClarification"] != "time" {
		t.Fatalf("promise not marked as awaiting a time: %+v", row)
	}
	if len(st.Meta["voice_call_cards"].(map[string]any)) != 1 {
		t.Fatal("card missing")
	}
}

// TestCallPromiseWithExplicitTimeIsScheduled
// When the caller does state a time, the promise becomes a real reminder at
// that time — the clarification path must not swallow every promise.
func TestCallPromiseWithExplicitTimeIsScheduled(t *testing.T) {
	s := newTestService(t)
	fireAt := time.Now().UTC().Add(3 * time.Hour).Format(time.RFC3339)
	s.SetLLM(&fakeLLM{responses: []llm.Response{{Content: `{"memories":[],"todos":[{"what":"提醒吃药","fireAt":"` + fireAt + `"}]}`}}})
	if err := s.OnCallEndedFor(context.Background(), "timed", 30, []string{"对方: 三小时后提醒我吃药"}); err != nil {
		t.Fatal(err)
	}
	st := s.st.Snapshot()
	d, err := readConsole(&st)
	if err != nil || len(d.Schedules) != 1 {
		t.Fatalf("explicit time was not scheduled: %+v %v", d.Schedules, err)
	}
	want, _ := time.Parse(time.RFC3339, fireAt)
	if d.Schedules[0].FireAt.Sub(want).Abs() > time.Second {
		t.Fatalf("reminder time drifted: got %v want %v", d.Schedules[0].FireAt, want)
	}
	if pending, _ := st.Meta["console.v1"].(map[string]any)["call_promises"].([]any); len(pending) != 0 {
		t.Fatalf("a timed promise should not also wait for clarification: %+v", pending)
	}
}

func TestChannelsStopDoesNotHoldServiceMutexAndStopWins(t *testing.T) {
	s := newTestService(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	conn := channel.NewConnection(channel.ChannelConfig{ID: "offline"}, func(context.Context) error {
		_ = s.Config() // Would deadlock if lifecycle I/O still ran under s.mu.
		close(entered)
		<-release
		return nil
	})
	s.mu.Lock()
	s.running = true
	s.channels = map[string]*channelRuntime{"test": {conn: conn}}
	s.mu.Unlock()
	go func() { s.startChannels(); close(done) }()
	<-entered
	s.mu.Lock()
	s.running = false
	s.mu.Unlock()
	stopped := make(chan struct{})
	go func() { s.stopChannels(); close(stopped) }()
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("rewire blocked on service mutex")
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("stop blocked")
	}
	s.startChannels()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.channels) != 0 {
		t.Fatal("channel installed after service stop")
	}
}
