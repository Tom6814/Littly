package app

import (
	"context"
	"strings"
	"testing"
)

// TestToolRefusalCarriesAMachineReason
// A refusal must be branchable: "not permitted", "no such capability" and
// "malformed arguments" are different problems and must not arrive as the same
// prose.
func TestToolRefusalCarriesAMachineReason(t *testing.T) {
	s := newTestService(t)
	guest := TurnScope{ActorID: "alice", AudienceID: "alice", Channel: "snowluma",
		ConversationID: "private:alice", ConversationType: "private"}

	cases := []struct {
		name    string
		tool    string
		args    string
		scope   TurnScope
		reason  ToolUnavailableReason
	}{
		{"permission", "terminal_exec", `{"command":"ls"}`, guest, ToolReasonNotPermitted},
		{"unknown", "no_such_tool", `{}`, TurnScope{ActorID: OwnerID, AudienceID: OwnerID, Channel: "web", ConversationID: "web:owner", ConversationType: "private"}, ToolReasonUnsupportedSurface},
		{"malformed", "memory_search", `{not json`, guest, ToolReasonBadArguments},
		{"owner-only-correct", "memory_correct", `{"old_id":"x","title":"t","body":"b"}`, guest, ToolReasonNotPermitted},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scope := tc.scope
			_, err := s.execToolScope(context.Background(), tc.tool, tc.args, &scope)
			if err == nil {
				t.Fatalf("%s should have failed", tc.tool)
			}
			if got := toolErrorReason(err); got != tc.reason {
				t.Fatalf("reason %q, want %q (%v)", got, tc.reason, err)
			}
			rendered := toolResultError(err)
			if !strings.HasPrefix(rendered, "error["+string(tc.reason)+"]") {
				t.Fatalf("rendered result lost the reason token: %q", rendered)
			}
		})
	}
}

// TestPermittedToolStillWorks
// Adding reason codes must not turn a permitted call into a refusal.
func TestPermittedToolStillWorks(t *testing.T) {
	s := newTestService(t)
	owner := TurnScope{ActorID: OwnerID, AudienceID: OwnerID, Channel: "web",
		ConversationID: "web:owner", ConversationType: "private"}
	out, err := s.execToolScope(context.Background(), "memory_search", `{"query":"x"}`, &owner)
	if err != nil {
		t.Fatalf("owner memory_search failed: %v", err)
	}
	// An empty result must be a list, not null: "nothing found" is an answer.
	if strings.TrimSpace(out) != "[]" {
		t.Fatalf("empty search rendered as %q", out)
	}
}

// TestUnavailableReasonsAreDistinct
// The set exists so a caller can branch; collapsing any two would defeat it.
func TestUnavailableReasonsAreDistinct(t *testing.T) {
	seen := map[ToolUnavailableReason]bool{}
	for _, r := range []ToolUnavailableReason{
		ToolReasonUnsupportedSurface, ToolReasonMissingConfig, ToolReasonNotPermitted,
		ToolReasonDisabled, ToolReasonUnavailable, ToolReasonBadArguments,
	} {
		if seen[r] {
			t.Fatalf("duplicate reason %q", r)
		}
		seen[r] = true
		if strings.TrimSpace(toolReasonLabel(r)) == "" {
			t.Fatalf("reason %q has no label", r)
		}
	}
	if len(seen) != 6 {
		t.Fatalf("reason count %d", len(seen))
	}
}
