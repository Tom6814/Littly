package app

import (
	"context"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

// TestPreferenceStaysWithItsSubject
// A preference stated by Alice is Alice's. It must never be served as Bob's
// preference merely because it was phrased the same way.
func TestPreferenceStaysWithItsSubject(t *testing.T) {
	s := newTestService(t)
	if _, err := s.addMemory(store.Memory{
		Title: "喜欢喝乌龙", Body: "喜欢喝乌龙茶", Visibility: "relationship",
		VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"},
		Assertion: "user_statement", EventTime: s.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	alice := Viewer{Kind: "person", PersonID: "alice"}
	bob := Viewer{Kind: "person", PersonID: "bob"}

	got, err := s.memoriesForScope(context.Background(), "乌龙", time.Time{}, time.Time{}, alice, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("alice lost her own preference: %d", len(got))
	}
	leak, err := s.memoriesForScope(context.Background(), "乌龙", time.Time{}, time.Time{}, bob, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range leak {
		if m.VisibilityPeopleID == "alice" {
			t.Fatal("alice's preference served to bob")
		}
	}
}

// TestHearsayIsNotTheSubjectsOwnStatement
// What Alice says about Bob is recorded as Alice's report, not as something
// Bob said about himself.
func TestHearsayIsNotTheSubjectsOwnStatement(t *testing.T) {
	s := newTestService(t)
	mem, err := s.addMemory(store.Memory{
		Title: "Bob 换了工作", Body: "Alice 说 Bob 换了工作", Visibility: "relationship",
		VisibilityPeopleID: "alice", PeopleIDs: []string{"alice", "bob"},
		Assertion: "other_statement", EventTime: s.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if mem.Assertion != "other_statement" {
		t.Fatalf("hearsay was recorded as %q", mem.Assertion)
	}
	// Bob is a subject of the event but not the author of the claim.
	if mem.VisibilityPeopleID == "bob" {
		t.Fatal("hearsay became bob's own relationship memory")
	}
	if bobSees := (Viewer{Kind: "person", PersonID: "bob"}).Allows(mem); bobSees {
		t.Fatal("hearsay leaked into bob's private view")
	}
}

// TestOneEventVisibleFromEachParticipantsView
// A single multi-person event has one record. Each participant sees it from
// their own side, and a correction updates every view because there is only
// one source of truth.
func TestOneEventVisibleFromEachParticipantsView(t *testing.T) {
	s := newTestService(t)
	ev := store.SourceEvent{
		ID: "evt-shared", PersonID: "alice", ConversationID: "snowluma:group:9",
		ConversationType: "group", Channel: "snowluma",
		ActorID: "alice", SubjectIDs: []string{"alice", "bob"},
		ParticipantIDs: []string{"alice", "bob"},
		AudienceScope:  store.AudienceGroupShared,
		Role:           "user", Kind: store.EventKindMessage,
		Content:    "我们一起去看海吧",
		OccurredAt: s.Now(), RecordedAt: s.Now(), TimePrecision: store.PrecisionExact,
	}
	if err := s.st.Archive().WithTx(context.Background(), func(tx store.ArchiveTx) error {
		return tx.AppendEvent(ev)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.Archive().UpdateEvent(context.Background(), ev.ID, "我们一起去看山吧"); err != nil {
		t.Fatal(err)
	}
	// One record, corrected once, readable by both participants.
	all := s.allArchiveMessages()
	var found int
	for _, m := range all {
		if m.ID == ev.ID {
			found++
			if m.Content != "我们一起去看山吧" {
				t.Fatalf("correction not visible: %q", m.Content)
			}
		}
	}
	if found != 1 {
		t.Fatalf("multi-person event stored %d times", found)
	}
	for _, personID := range []string{"alice", "bob"} {
		seen := s.archiveMessages(store.ArchiveQuery{ConversationID: "snowluma:group:9", ParticipantID: personID})
		if len(seen) != 1 {
			t.Fatalf("%s cannot see the shared event: %d", personID, len(seen))
		}
	}
}

// TestPlanExpiryIsNotCompletion
// A plan that has passed its target time is not something that happened.
func TestPlanExpiryIsNotCompletion(t *testing.T) {
	s := newTestService(t)
	past := s.Now().AddDate(0, 0, -3)
	mem, err := s.addMemory(store.Memory{
		Title: "周末去看展", Body: "约好周末去看展", Visibility: "relationship",
		VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"},
		Assertion: "plan", Status: "active", TargetTime: &past, EventTime: s.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if mem.Assertion != "plan" {
		t.Fatalf("plan recorded as %q", mem.Assertion)
	}
	if mem.Status == "completed" || mem.Status == "fulfilled" {
		t.Fatalf("an expired plan became a completed fact: %q", mem.Status)
	}
	// It is still a plan, not an event that took place.
	if mem.Assertion == "event" {
		t.Fatal("plan was rewritten as an event after its target time passed")
	}
}

// TestGroupNeverUnlocksRelationshipMemory
// Being in a group with Alice does not let the group read Alice's private
// relationship memories.
func TestGroupNeverUnlocksRelationshipMemory(t *testing.T) {
	alicePrivate := store.Memory{
		Visibility: "relationship", VisibilityPeopleID: "alice", Status: "active",
	}
	group := scopeForChat("bob", "", "snowluma", "snowluma:group:9", "group")
	if group.Viewer().Allows(alicePrivate) {
		t.Fatal("group unlocked alice's relationship memory")
	}
	alicePrivate2 := scopeForChat("alice", "alice", "web", "web:owner", "private")
	if !alicePrivate2.Viewer().Allows(store.Memory{
		Visibility: "relationship", VisibilityPeopleID: "alice", Status: "active",
	}) {
		t.Fatal("alice cannot read her own relationship memory")
	}
}

// TestInternalThinkingCanReadPrivateButDoesNotWidenRecall
// Admin/internal thinking may read a private memory; that does not make the
// same memory visible to an ordinary turn.
func TestInternalThinkingCanReadPrivateButDoesNotWidenRecall(t *testing.T) {
	private := store.Memory{Visibility: "private", Status: "active"}
	internal := Viewer{Kind: "self", Internal: true}
	if !internal.Allows(private) {
		t.Fatal("internal thinking cannot read a private memory")
	}
	external := Viewer{Kind: "person", PersonID: "alice"}
	if external.Allows(private) {
		t.Fatal("private memory reachable from an external turn")
	}
}

// TestSupersededMemoryStopsBeingServed
// A corrected fact supersedes the old one; only the current version is served.
func TestSupersededMemoryStopsBeingServed(t *testing.T) {
	s := newTestService(t)
	old, err := s.addMemory(store.Memory{
		Title: "住在杭州", Body: "住在杭州", Visibility: "relationship",
		VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"}, EventTime: s.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.correctMemory(old.ID, "住在苏州", "住在苏州", "她后来纠正了"); err != nil {
		t.Fatal(err)
	}
	viewer := Viewer{Kind: "person", PersonID: "alice"}
	var bodies []string
	for _, m := range s.st.Snapshot().Memories {
		if viewer.Allows(m) {
			bodies = append(bodies, m.Body)
		}
	}
	for _, body := range bodies {
		if body == "住在杭州" {
			t.Fatal("superseded memory is still served")
		}
	}
	if len(bodies) != 1 || bodies[0] != "住在苏州" {
		t.Fatalf("wrong current memory: %v", bodies)
	}
}
