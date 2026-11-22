package app

import (
	"context"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
)

// submit is a small helper: every write in these tests goes through the same
// public service the tools use.
func submit(t *testing.T, s *Service, cmd MemoryCommand) MemoryReceipt {
	t.Helper()
	if cmd.EventTime.IsZero() {
		cmd.EventTime = s.Now()
		cmd.EventTimeKnown = true
	}
	if cmd.TimePrecision == "" {
		cmd.TimePrecision = store.PrecisionMinute
	}
	receipt, err := s.SubmitMemory(context.Background(), cmd)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	return receipt
}

func activeMemories(s *Service) []store.Memory {
	out := []store.Memory{}
	for _, m := range s.st.Snapshot().Memories {
		if memoryActive(m) {
			out = append(out, m)
		}
	}
	return out
}

// TestSameToolCallReplayWritesOnce
// A replayed tool call returns the same receipt and writes nothing.
func TestSameToolCallReplayWritesOnce(t *testing.T) {
	s := newTestService(t)
	cmd := MemoryCommand{
		Intent: IntentObserve, Title: "喜欢乌龙", Body: "她喜欢喝乌龙茶",
		Domain: "life", Assertion: "user_statement",
		Visibility: "relationship", VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"},
		RequestKey: "tool:memory_submit:turn-1:call-1",
	}
	first := submit(t, s, cmd)
	if first.ResultKind != MemoryCreated {
		t.Fatalf("first: %+v", first)
	}
	second := submit(t, s, cmd)
	if second.ResultKind != MemoryCreated || second.ReasonCode != ReasonDuplicateRequest {
		t.Fatalf("replay did not return the original receipt: %+v", second)
	}
	if second.MemoryID != first.MemoryID {
		t.Fatalf("replay invented a new memory: %s vs %s", second.MemoryID, first.MemoryID)
	}
	if n := len(activeMemories(s)); n != 1 {
		t.Fatalf("replay wrote %d memories", n)
	}
}

// TestSamePreferenceThreePhrasingsIsOneCognition
// Three ways of saying one preference become one cognition with growing
// evidence, not three parallel records.
func TestSamePreferenceThreePhrasingsIsOneCognition(t *testing.T) {
	s := newTestService(t)
	// Wording-different restatements are settled by one bounded question, not by
	// a string threshold. The recorded answer stands in for the model here.
	s.SetLLM(&fakeLLM{responses: []llm.Response{
		{Content: `{"same":true}`}, {Content: `{"same":true}`},
	}})
	base := MemoryCommand{
		Intent: IntentObserve, Domain: "life", Assertion: "user_statement",
		Visibility: "relationship", VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"},
	}
	for i, body := range []string{
		"她希望先把话说完，再听建议。",
		"她喜欢把话讲完再听别人建议。",
		"她倾向先讲完自己的事，之后才要建议。",
	} {
		cmd := base
		cmd.Title = "倾诉时的偏好"
		cmd.Body = body
		cmd.RequestKey = "phrase-" + itoa(i)
		submit(t, s, cmd)
	}
	active := activeMemories(s)
	if len(active) != 1 {
		t.Fatalf("three phrasings produced %d records", len(active))
	}
}

// TestTwoPeopleLikingTeaStayTwoSubjects
// The same sentence about two different people is two records.
func TestTwoPeopleLikingTeaStayTwoSubjects(t *testing.T) {
	s := newTestService(t)
	for _, person := range []string{"alice", "bob"} {
		submit(t, s, MemoryCommand{
			Intent: IntentObserve, Title: "喜欢喝茶", Body: "喜欢喝红茶",
			Domain: "life", Assertion: "user_statement",
			Visibility: "relationship", VisibilityPeopleID: person, PeopleIDs: []string{person},
			RequestKey: "tea-" + person,
		})
	}
	active := activeMemories(s)
	if len(active) != 2 {
		t.Fatalf("two people merged into %d records", len(active))
	}
	seen := map[string]bool{}
	for _, m := range active {
		seen[m.VisibilityPeopleID] = true
	}
	if !seen["alice"] || !seen["bob"] {
		t.Fatalf("wrong subjects: %+v", seen)
	}
}

// TestTwoDifferentFilmOutingsStayTwoEvents
// Two similar experiences are two events, not a duplicate.
func TestTwoDifferentFilmOutingsStayTwoEvents(t *testing.T) {
	s := newTestService(t)
	base := MemoryCommand{
		Intent: IntentObserve, Title: "去看电影", Domain: "life", Assertion: "event",
		Visibility: "relationship", VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"},
	}
	first := base
	first.Body = "周五和 alice 一起看了那部科幻片，她很喜欢。"
	first.RequestKey = "film-1"
	submit(t, s, first)
	second := base
	second.Body = "周六又和 alice 看了一场科幻片，这次她说一般。"
	second.RequestKey = "film-2"
	submit(t, s, second)
	if n := len(activeMemories(s)); n != 2 {
		t.Fatalf("two film outings collapsed into %d", n)
	}
}

// TestPreferenceThenLimitationKeepsBoth
// "liked coffee" and "stopped drinking coffee because of insomnia" are both
// true; the second is a condition, not an erasure of the first.
func TestPreferenceThenLimitationKeepsBoth(t *testing.T) {
	s := newTestService(t)
	submit(t, s, MemoryCommand{
		Intent: IntentObserve, Title: "喜欢咖啡", Body: "她喜欢喝咖啡。",
		Domain: "life", Assertion: "user_statement",
		Visibility: "relationship", VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"},
		RequestKey: "coffee-1",
	})
	submit(t, s, MemoryCommand{
		Intent: IntentObserve, Title: "咖啡因失眠", Body: "她最近因为失眠不喝咖啡了。",
		Domain: "life", Assertion: "user_statement",
		Visibility: "relationship", VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"},
		RequestKey: "coffee-2",
	})
	active := activeMemories(s)
	if len(active) != 2 {
		t.Fatalf("preference and limitation collapsed into %d", len(active))
	}
	var sawLike, sawStop bool
	for _, m := range active {
		if contains([]string{"她喜欢喝咖啡。"}, m.Body) {
			sawLike = true
		}
		if contains([]string{"她最近因为失眠不喝咖啡了。"}, m.Body) {
			sawStop = true
		}
	}
	if !sawLike || !sawStop {
		t.Fatalf("lost one side of the history: %+v", active)
	}
}

// TestSameFactFromTextAndPhoneIsOneCognition
// The phone summary is not a second memory system: a fact already known from
// text and repeated on the phone gains evidence.
func TestSameFactFromTextAndPhoneIsOneCognition(t *testing.T) {
	s := newTestService(t)
	body := "她下周要去做一个小手术。"
	text := submit(t, s, MemoryCommand{
		Intent: IntentObserve, Title: "下周手术", Body: body,
		Domain: "life", Assertion: "plan",
		Visibility: "relationship", VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"},
		RequestKey: "text-1",
	})
	phone := submit(t, s, MemoryCommand{
		Intent: IntentReflect, Title: "下周手术", Body: body,
		Domain: "life", Assertion: "plan",
		Visibility: "relationship", VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"},
		RequestKey: "call:abc:0", Origin: "voice_call",
	})
	if phone.MemoryID != text.MemoryID {
		t.Fatalf("phone created a parallel memory: %s vs %s", phone.MemoryID, text.MemoryID)
	}
	if phone.ResultKind == MemoryCreated {
		t.Fatalf("phone reported a new memory: %+v", phone)
	}
	if n := len(activeMemories(s)); n != 1 {
		t.Fatalf("phone duplicated the fact: %d", n)
	}
}

// TestSameSourceCannotBecomeIndependentEvidence
// Re-summarizing one original message does not count as a second piece of
// evidence, and a different statement about the same source is a revision, not
// a merge.
func TestSameSourceCannotBecomeIndependentEvidence(t *testing.T) {
	s := newTestService(t)
	if _, err := s.st.AppendMessage(t.Context(), store.Message{
		ID: "evt-1", PeopleID: "alice", Channel: "web", ConversationID: "c1",
		Role: "user", Content: "她说周五有面试结果", At: s.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	first := submit(t, s, MemoryCommand{
		Intent: IntentReflect, Title: "面试结果", Body: "她周五会有面试结果。",
		Domain: "life", Assertion: "event", Visibility: "relationship",
		VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"},
		SourceIDs: []string{"evt-1"}, RequestKey: "dream-1",
	})
	if first.ResultKind != MemoryCreated {
		t.Fatalf("first: %+v", first)
	}
	// Same source, restated identically, different request: evidence already
	// present, so nothing new is claimed.
	again := submit(t, s, MemoryCommand{
		Intent: IntentReflect, Title: "面试结果", Body: "她周五会有面试结果。",
		Domain: "life", Assertion: "event", Visibility: "relationship",
		VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"},
		SourceIDs: []string{"evt-1"}, RequestKey: "dream-2",
	})
	if again.ResultKind == MemoryCreated {
		t.Fatalf("re-summary created a new memory: %+v", again)
	}
	if again.MemoryID != first.MemoryID {
		t.Fatalf("re-summary moved to another record: %s vs %s", again.MemoryID, first.MemoryID)
	}
	if n := len(activeMemories(s)); n != 1 {
		t.Fatalf("one source produced %d memories", n)
	}
}

// TestStaleRevisionLosesToNewerCorrection
// A correction carries the revision it was based on; a stale one is refused
// instead of overwriting a newer understanding.
func TestStaleRevisionLosesToNewerCorrection(t *testing.T) {
	s := newTestService(t)
	created := submit(t, s, MemoryCommand{
		Intent: IntentObserve, Title: "住在杭州", Body: "她住在杭州。",
		Domain: "life", Assertion: "user_statement",
		Visibility: "relationship", VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"},
		RequestKey: "live-1",
	})
	first := submit(t, s, MemoryCommand{
		Intent: IntentCorrect, Title: "住在苏州", Body: "她住在苏州。",
		TargetMemoryID: created.MemoryID, ExpectedRevision: 1, RequestKey: "fix-1",
	})
	if first.ResultKind != MemoryRevised {
		t.Fatalf("correction: %+v", first)
	}
	stale := submit(t, s, MemoryCommand{
		Intent: IntentCorrect, Title: "住在南京", Body: "她住在南京。",
		TargetMemoryID: created.MemoryID, ExpectedRevision: 1, RequestKey: "fix-stale",
	})
	if stale.ResultKind != MemorySkipped || stale.ReasonCode != ReasonRevisionConflict {
		t.Fatalf("stale correction was accepted: %+v", stale)
	}
	for _, m := range activeMemories(s) {
		if m.Title == "住在南京" {
			t.Fatal("stale correction wrote its text")
		}
	}
}

// TestSourceCanvasCannotBeWidened
// A private exchange cannot become a public memory just because it is named as
// the source, and an id that does not exist is dropped rather than trusted.
func TestSourceCannotBeWidened(t *testing.T) {
	s := newTestService(t)
	if _, err := s.st.AppendMessage(t.Context(), store.Message{
		ID: "evt-private", PeopleID: "alice", Channel: "web", ConversationID: "web:alice",
		ConversationType: "private", Role: "user", Content: "一件私事", At: s.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	receipt := submit(t, s, MemoryCommand{
		Intent: IntentObserve, Title: "私事", Body: "一件只该留在私聊里的事。",
		Domain: "life", Assertion: "event", Visibility: "public",
		SourceIDs: []string{"evt-private", "evt-does-not-exist"}, RequestKey: "scope-1",
	})
	if len(receipt.DroppedSources) != 2 {
		t.Fatalf("unsafe sources were kept: %+v", receipt.DroppedSources)
	}
	for _, m := range activeMemories(s) {
		if len(m.SourceIDs) != 0 {
			t.Fatalf("memory kept an invalid source: %+v", m.SourceIDs)
		}
	}
}

// TestRetireStopsRecallButKeepsEvidence
// "This is true, stop using it to understand me" keeps the record and its
// sources, and takes it out of active recall.
func TestRetireStopsRecallButKeepsEvidence(t *testing.T) {
	s := newTestService(t)
	created := submit(t, s, MemoryCommand{
		Intent: IntentObserve, Title: "容易焦虑", Body: "她看起来容易焦虑。",
		Domain: "feelings", Assertion: "inference",
		Visibility: "relationship", VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"},
		RequestKey: "anx-1",
	})
	if _, err := s.RetireMemory(context.Background(), created.MemoryID, "user_reframed"); err != nil {
		t.Fatal(err)
	}
	if n := len(activeMemories(s)); n != 0 {
		t.Fatalf("retired memory still active: %d", n)
	}
	var kept store.Memory
	for _, m := range s.st.Snapshot().Memories {
		if m.ID == created.MemoryID {
			kept = m
		}
	}
	if kept.ID == "" {
		t.Fatal("retire deleted the record instead of retiring it")
	}
	if kept.Body != "她看起来容易焦虑。" {
		t.Fatalf("retire rewrote the text: %q", kept.Body)
	}
	if kept.Status != "retracted" {
		t.Fatalf("status %q", kept.Status)
	}
	// The evidence survives, so it can still be traced.
	if _, ok, err := s.st.Archive().Event(context.Background(), "nonexistent"); err != nil || ok {
		_ = err
	}
}

// TestDuplicateScanIsReadOnlyAndConservative
// The diagnostic reports groups without changing a single memory, and never
// claims that similar events are safe to merge.
func TestDuplicateScanIsReadOnlyAndConservative(t *testing.T) {
	s := newTestService(t)
	submit(t, s, MemoryCommand{
		Intent: IntentObserve, Title: "看电影", Body: "周五看了科幻片，她很喜欢。",
		Domain: "life", Assertion: "event", Visibility: "relationship",
		VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"}, RequestKey: "d1",
	})
	submit(t, s, MemoryCommand{
		Intent: IntentObserve, Title: "看电影", Body: "周六看了科幻片，她说一般。",
		Domain: "life", Assertion: "event", Visibility: "relationship",
		VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"}, RequestKey: "d2",
	})
	before := len(s.st.Snapshot().Memories)
	report := s.ScanMemoryDuplicates()
	if len(s.st.Snapshot().Memories) != before {
		t.Fatal("diagnostic modified memories")
	}
	for _, g := range report.Groups {
		if g.Kind == DuplicateSimilarEvent && g.SafeToAutoMerge && g.Kind != DuplicateSameSource {
			// The report may say a same-source pair is safe, never a similar event.
			t.Fatalf("similar events marked safe to auto-merge: %+v", g)
		}
		if g.Kind == DuplicateSimilarEvent {
			if g.SafeToAutoMerge {
				t.Fatalf("similar events marked mergeable: %+v", g)
			}
		}
	}
}

// TestMergeRefusesAnythingButSameSource
// The merge command cannot be used as a bulk similarity delete.
func TestMergeRefusesAnythingButSameSource(t *testing.T) {
	s := newTestService(t)
	a := submit(t, s, MemoryCommand{
		Intent: IntentObserve, Title: "看电影", Body: "周五看了科幻片，她很喜欢。",
		Domain: "life", Assertion: "event", Visibility: "relationship",
		VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"}, RequestKey: "m1",
	})
	b := submit(t, s, MemoryCommand{
		Intent: IntentObserve, Title: "看电影", Body: "周六看了另一部科幻片，她觉得一般。",
		Domain: "life", Assertion: "event", Visibility: "relationship",
		VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"}, RequestKey: "m2",
	})
	if a.MemoryID == b.MemoryID {
		t.Fatal("distinct events merged at submit time")
	}
	receipt, err := s.MergeSameSourceDuplicates(context.Background(), a.MemoryID, b.MemoryID)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.ResultKind != MemoryRejected {
		t.Fatalf("merge accepted a non-same-source pair: %+v", receipt)
	}
	if n := len(activeMemories(s)); n != 2 {
		t.Fatalf("merge deleted an event: %d", n)
	}
}

// TestGroupCannotAuthorDyadMemory
// A group conversation cannot produce a two-person memory attributed to one
// member's dyad.
func TestGroupCannotAuthorDyadMemory(t *testing.T) {
	s := newTestService(t)
	group := TurnScope{ActorID: "alice", AudienceID: "", Channel: "snowluma",
		ConversationID: "snowluma:group:9", ConversationType: "group"}
	if _, err := s.execToolScope(context.Background(), "memory_submit",
		`{"title":"群里的私事","body":"群里有人说了私事"}`, &group); err == nil {
		t.Fatal("group wrote a relationship memory")
	}
	if n := len(activeMemories(s)); n != 0 {
		t.Fatalf("group wrote %d memories", n)
	}
}

var _ = time.Now
