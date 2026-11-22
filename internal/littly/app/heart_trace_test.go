package app

import (
	"strings"
	"testing"
)

// TestHeartTraceStaysWithItsPerson
// A trace about Alice is relationship context for Alice. It must not appear when
// she is talking to Bob, whatever the operator did in the console.
func TestHeartTraceStaysWithItsPerson(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "90001", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := s.EnsureContact("snowluma", "90002", "Bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendHeartTrace(t.Context(), alice.ID, "她说话总会先笑一下。", nil); err != nil {
		t.Fatal(err)
	}
	alicePrompt := s.PromptForTurn(s.PreviewContext(
		scopeForChat(alice.ID, alice.ID, "snowluma", "private:"+alice.ID, "private")), nil, "", "")
	if !strings.Contains(alicePrompt, "<heart_trace>") || !strings.Contains(alicePrompt, "先笑一下") {
		t.Fatalf("alice's trace missing from her own conversation:\n%s", alicePrompt)
	}
	bobPrompt := s.PromptForTurn(s.PreviewContext(
		scopeForChat(bob.ID, bob.ID, "snowluma", "private:"+bob.ID, "private")), nil, "", "")
	if strings.Contains(bobPrompt, "先笑一下") || strings.Contains(bobPrompt, "<heart_trace>") {
		t.Fatalf("alice's trace leaked into bob's conversation:\n%s", bobPrompt)
	}
}

// TestOperatorReadingDoesNotWidenRecall
// Reading the list is a different code path from the prompt. Viewing it must not
// make the trace visible to anyone else.
func TestOperatorReadingDoesNotWidenRecall(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "90003", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendHeartTrace(t.Context(), alice.ID, "他只在那天提过一次。", nil); err != nil {
		t.Fatal(err)
	}
	// The operator reads it.
	if got := s.HeartTracesFor(alice.ID); len(got) != 1 {
		t.Fatalf("operator read %v", got)
	}
	// The owner's own private conversation does not gain it.
	ownerPrompt := s.PromptForTurn(s.PreviewContext(
		scopeForChat(OwnerID, OwnerID, "web", "web:owner", "private")), nil, "", "")
	if strings.Contains(ownerPrompt, "只在那天提过一次") {
		t.Fatalf("a trace about alice entered the owner's conversation:\n%s", ownerPrompt)
	}
}

// TestInternalThinkingNeverLoadsATrace
// Her private thinking is not a place where a relationship trace becomes
// quotable.
func TestInternalThinkingNeverLoadsATrace(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "90004", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendHeartTrace(t.Context(), alice.ID, "内部不该看到这句。", nil); err != nil {
		t.Fatal(err)
	}
	internal := scopeForChat(alice.ID, alice.ID, "snowluma", "private:"+alice.ID, "private")
	internal.Internal = true
	prompt := s.PromptForTurn(s.PreviewContext(internal), nil, "", "")
	if strings.Contains(prompt, "内部不该看到这句") {
		t.Fatalf("an internal turn loaded a heart trace:\n%s", prompt)
	}
}

// TestHeartTraceValidation
func TestHeartTraceValidation(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "90005", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendHeartTrace(t.Context(), "", "x", nil); err == nil {
		t.Fatal("empty person accepted")
	}
	if _, err := s.AppendHeartTrace(t.Context(), alice.ID, "   ", nil); err == nil {
		t.Fatal("empty body accepted")
	}
	if _, err := s.AppendHeartTrace(t.Context(), "nobody", "x", nil); err == nil {
		t.Fatal("unknown person accepted")
	}
	trace, err := s.AppendHeartTrace(t.Context(), alice.ID, "ok", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteHeartTrace(trace.ID); err != nil {
		t.Fatal(err)
	}
	if got := s.HeartTracesFor(alice.ID); len(got) != 0 {
		t.Fatalf("delete left %v", got)
	}
	if err := s.DeleteHeartTrace(trace.ID); err == nil {
		t.Fatal("deleting a missing trace succeeded")
	}
}

// TestHeartTraceToolScopesToTheAudience
// The tool cannot name a different person: the audience comes from the turn.
func TestHeartTraceToolScopesToTheAudience(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "90006", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	scope := scopeForChat(alice.ID, alice.ID, "snowluma", "private:"+alice.ID, "private")
	if _, err := s.execToolScope(t.Context(), "heart_trace_write", `{"body":"她今天说话比平时轻。"}`, &scope); err != nil {
		t.Fatal(err)
	}
	traces := s.HeartTracesFor(alice.ID)
	if len(traces) != 1 || !strings.Contains(traces[0].Body, "比平时轻") {
		t.Fatalf("trace not recorded for the audience: %v", traces)
	}
	// The tool is not offered where there is no single counterparty.
	group := scopeForChat(alice.ID, "", "snowluma", "snowluma:group:1", "group")
	for _, tool := range s.toolSpecsForScope(group) {
		if tool.Function.Name == "heart_trace_write" {
			t.Fatal("heart_trace_write offered in a group")
		}
	}
	internal := scopeForChat(alice.ID, alice.ID, "snowluma", "private:"+alice.ID, "private")
	internal.Internal = true
	for _, tool := range s.toolSpecsForScope(internal) {
		if tool.Function.Name == "heart_trace_write" {
			t.Fatal("heart_trace_write offered in internal thinking")
		}
	}
}

// TestGroupCannotWriteAHeartTrace
// A group has no single counterparty, so a trace there has no owner.
func TestGroupCannotWriteAHeartTrace(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "90007", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	group := scopeForChat(alice.ID, "", "snowluma", "snowluma:group:2", "group")
	_, err = s.execToolScope(t.Context(), "heart_trace_write", `{"body":"x"}`, &group)
	if err == nil {
		t.Fatal("a group wrote a heart trace")
	}
	if got := toolErrorReason(err); got != ToolReasonUnsupportedSurface {
		t.Fatalf("reason %q", got)
	}
}

// TestHeartTraceNeverCarriesAWhisper
// A whisper is hers alone. Recording or reading a trace must not surface one.
func TestHeartTraceNeverCarriesAWhisper(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "90008", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendWhisper("这句只给我自己看。", []string{alice.ID}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendHeartTrace(t.Context(), alice.ID, "她今天来得早。", nil); err != nil {
		t.Fatal(err)
	}
	prompt := s.PromptForTurn(s.PreviewContext(
		scopeForChat(alice.ID, alice.ID, "snowluma", "private:"+alice.ID, "private")), nil, "", "")
	if strings.Contains(prompt, "只给我自己看") {
		t.Fatalf("a whisper surfaced through the heart-trace path:\n%s", prompt)
	}
	if !strings.Contains(prompt, "今天来得早") {
		t.Fatalf("the trace itself is missing:\n%s", prompt)
	}
}
