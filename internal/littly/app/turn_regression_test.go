package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
)

type inspectingLLM struct{ requests []llm.Request }

func (f *inspectingLLM) Model() string { return "inspect" }
func (f *inspectingLLM) Chat(ctx context.Context, r llm.Request) (llm.Response, error) {
	f.requests = append(f.requests, r)
	if len(r.Tools) == 0 {
		return llm.Response{Content: `{"action":"immediate","reason":"chat"}`}, nil
	}
	return llm.Response{Content: "回答"}, nil
}
func TestCurrentInboundOccursOnceAndConversationIsolated(t *testing.T) {
	s := newTestService(t)
	f := &inspectingLLM{}
	s.SetLLM(f)
	if _, err := s.HandleChat(context.Background(), "只出现一次"); err != nil {
		t.Fatal(err)
	}
	request := f.requests[len(f.requests)-1]
	n := 0
	for _, m := range request.Messages {
		if m.Content == "只出现一次" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("input duplicated %d", n)
	}
	if _, err := s.st.AppendMessage(t.Context(), store.Message{ID: "other", PeopleID: "owner", ConversationID: "group:private-other", Role: "user", Content: "绝不能串群"}); err != nil {
		t.Fatal(err)
	}
	history := s.chatHistoryFor(s.Person().ID, "web:owner", 32)
	for _, m := range history {
		if m.Content == "绝不能串群" {
			t.Fatal("cross conversation history")
		}
	}
}
func TestNonModelConfigurationDoesNotDiscardClient(t *testing.T) {
	s := newTestService(t)
	f := &inspectingLLM{}
	s.SetLLM(f)
	if err := s.UpdateConfig(func(c *config.Config) { c.Person.Name = "测试名字" }); err != nil {
		t.Fatal(err)
	}
	if s.LLM() != f {
		t.Fatal("non brain change discarded model")
	}
}

// TestReplyDecisionSeesTheRealTurnContext
// The decision must use the turn it belongs to. It previously rebuilt a context
// hard-coded to the owner's web conversation, so a channel message was described
// with the wrong conversation and the wrong gap.
func TestReplyDecisionSeesTheRealTurnContext(t *testing.T) {
	s := newTestService(t)
	f := &inspectingLLM{}
	s.SetLLM(f)
	alice, err := s.EnsureContact("snowluma", "20002", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	// A real earlier exchange in this conversation, so a gap exists to report.
	if _, err := s.st.AppendMessage(t.Context(), store.Message{
		ID: "earlier", PeopleID: alice.ID, Channel: "snowluma",
		ConversationID: "private:" + alice.ID, ConversationType: "private",
		Role: "user", Content: "早上好", At: s.Now().Add(-3 * time.Hour),
		Origin: store.MessageOriginHuman, TimePrecision: store.PrecisionExact,
	}); err != nil {
		t.Fatal(err)
	}
	tc := s.buildTurnTimeContext(TimeContextInput{
		PersonID: alice.ID, ConversationID: "private:" + alice.ID, Channel: "snowluma",
		ConversationType: "private", ReceivedAt: s.Now(), ReceivedKnown: true,
		Origin: store.MessageOriginHuman,
	})
	if d := s.DecideReply(t.Context(), alice, "在吗", tc); d.Action == "" {
		t.Fatal("no decision")
	}
	if len(f.requests) == 0 {
		t.Fatal("the decision never consulted the model")
	}
	prompt := f.requests[len(f.requests)-1].Messages[1].Content
	if strings.Contains(prompt, "web:owner") {
		t.Fatalf("decision used the owner's web conversation:\n%s", prompt)
	}
	// Both gaps are labelled for what they measure.
	if !strings.Contains(prompt, "这个会话上一次有人说话") || !strings.Contains(prompt, "这个人上次和她说话") {
		t.Fatalf("gaps are not distinguished:\n%s", prompt)
	}
	// The three-hour-old message in this conversation is the gap that is shown.
	if !strings.Contains(prompt, "小时") {
		t.Fatalf("the real gap was not reported:\n%s", prompt)
	}
}
