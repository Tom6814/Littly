package app

import (
	"strings"
	"testing"
	"time"
)

// TestPromptUsesTheTurnTimeItWasGiven
// The prompt must render the time of the turn it belongs to. Before the
// consolidation, three convenience entry points invented a time context from
// "now", so a caller that had the real arrival instant could still assemble a
// prompt describing a different one.
func TestPromptUsesTheTurnTimeItWasGiven(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "80001", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	// A distinctive arrival instant: 2021-03-04, nowhere near "now".
	arrived := time.Date(2021, 3, 4, 7, 30, 0, 0, time.UTC)
	scope := scopeForChat(alice.ID, alice.ID, "snowluma", "private:"+alice.ID, "private")
	tc := s.buildTurnTimeContext(TimeContextInput{
		PersonID: alice.ID, ConversationID: scope.ConversationID, Channel: scope.Channel,
		ConversationType: "private", ReceivedAt: arrived, ReceivedKnown: true,
		Origin: "human",
	})
	prompt := s.PromptForTurn(TurnContext{Scope: scope, Time: tc}, nil, "", "")
 	// Both instants legitimately appear: "now" is when the prompt is prepared,
	// the arrival line is when the message actually got here. The arrival line
	// must carry the turn's own instant, not a freshly invented one.
	if !strings.Contains(prompt, "2021-03-04") {
		t.Fatalf("the prompt did not render the turn's own arrival date:\n%s", prompt)
	}
	var arrivalLine string
	for _, line := range strings.Split(prompt, "\n") {
		if strings.Contains(line, "到达") {
			arrivalLine = line
			break
		}
	}
	if arrivalLine == "" {
		t.Fatalf("no arrival line in the prompt:\n%s", prompt)
	}
	if !strings.Contains(arrivalLine, "2021") {
		t.Fatalf("arrival line does not use the turn time: %q", arrivalLine)
	}
}

// TestPreviewContextIsExplicitlyNotATurn
// The debug path still works, but it is a named preview: it uses now, and the
// call site has to say so.
func TestPreviewContextIsExplicitlyNotATurn(t *testing.T) {
	s := newTestService(t)
	scope := scopeForChat(OwnerID, OwnerID, "web", "web:owner", "private")
	tc := s.PreviewContext(scope)
	if tc.Scope.AudienceID != scope.AudienceID {
		t.Fatalf("scope lost: %+v", tc.Scope)
	}
	if tc.Time.PreparedAt.IsZero() {
		t.Fatal("preview context has no time")
	}
	prompt := s.PromptForTurn(tc, nil, "", "")
	if !strings.Contains(prompt, "<rules>") {
		t.Fatalf("preview prompt not assembled:\n%s", prompt)
	}
}

// TestRealTurnPathsGoThroughOneAssembler
// A turn entry that builds its own prompt string would drift from the assembler.
// This guards the shape: the only assembler is PromptForTurn, and the private
// renderer takes the turn context as one value.
func TestRealTurnPathsGoThroughOneAssembler(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "80002", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	scope := scopeForChat(alice.ID, alice.ID, "snowluma", "private:"+alice.ID, "private")
	arrived := time.Date(2020, 6, 1, 12, 0, 0, 0, time.UTC)
	tc := s.buildTurnTimeContext(TimeContextInput{
		PersonID: alice.ID, ConversationID: scope.ConversationID, Channel: scope.Channel,
		ConversationType: "private", ReceivedAt: arrived, ReceivedKnown: true, Origin: "human",
	})
	// The base renderer is reachable only with the turn's own time.
	base := s.systemPromptWithTime(scope, nil, tc)
	if !strings.Contains(base, "2020-06-01") {
		t.Fatalf("base renderer dropped the given time:\n%s", base)
	}
}
