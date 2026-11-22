package app

import (
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

// TestHeartbeatLabelsEachHumanBaselineSeparately
// The heartbeat previously reported the owner's web conversation as "the last
// time someone spoke to you", which described a silence that did not exist when
// another person had written on another channel.
func TestHeartbeatLabelsEachHumanBaselineSeparately(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "30003", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	// Alice wrote ten minutes ago on her channel; the owner's web chat has been
	// quiet for three days.
	if _, err := s.st.AppendMessage(t.Context(), store.Message{
		ID: "alice-now", PeopleID: alice.ID, Channel: "snowluma",
		ConversationID: "private:" + alice.ID, ConversationType: "private",
		Role: "user", Content: "刚看到个好玩的", At: s.Now().Add(-10 * time.Minute),
		Origin: store.MessageOriginHuman, TimePrecision: store.PrecisionExact,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.AppendMessage(t.Context(), store.Message{
		ID: "owner-old", PeopleID: OwnerID, Channel: "web",
		ConversationID: "web:owner", ConversationType: "private",
		Role: "user", Content: "晚安", At: s.Now().Add(-72 * time.Hour),
		Origin: store.MessageOriginHuman, TimePrecision: store.PrecisionExact,
	}); err != nil {
		t.Fatal(err)
	}

	ctx := s.heartbeatContext("fallback", "test")
	if !strings.Contains(ctx, "最近一次有真人跟她说话") {
		t.Fatalf("global baseline missing:\n%s", ctx)
	}
	if !strings.Contains(ctx, "主人上次在网页上跟她说话") {
		t.Fatalf("owner baseline is not labelled as the web chat:\n%s", ctx)
	}
	// The global line must carry Alice's name and channel, not the owner's.
	var globalLine string
	for _, line := range strings.Split(ctx, "\n") {
		if strings.Contains(line, "最近一次有真人跟她说话") {
			globalLine = line
		}
	}
	if !strings.Contains(globalLine, "Alice") || !strings.Contains(globalLine, "snowluma") {
		t.Fatalf("global baseline does not name the real contact: %q", globalLine)
	}
	// It must not report three days: that is the owner's web gap, not reality.
	if strings.Contains(globalLine, "天") {
		t.Fatalf("global baseline reused the owner's web gap: %q", globalLine)
	}
}

// TestHeartbeatShowsCurrentPriorityRelationships
// A priority relationship has its own line, so her attention is not inferred
// from one channel.
func TestHeartbeatShowsCurrentPriorityRelationships(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "30004", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	if receipt, err := s.SetPriorityFocus(t.Context(), alice.ID, "manual", "常一起聊", nil, false); err != nil {
		t.Fatal(err)
	} else if receipt.ResultKind != FocusChanged {
		t.Fatalf("focus: %+v", receipt)
	}
	ctx := s.heartbeatContext("fallback", "test")
	if !strings.Contains(ctx, "重点关系 Alice") {
		t.Fatalf("priority relationship missing from the heartbeat:\n%s", ctx)
	}
}
