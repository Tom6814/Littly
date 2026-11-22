package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

// beginTestTurn opens a private web turn with an explicit request event id so a
// retry can be expressed the way a channel would express it.
func beginTestTurn(t *testing.T, s *Service, requestID, content string) TurnHandle {
	t.Helper()
	handle, err := s.BeginTurn(context.Background(), TurnInput{
		PersonID:         OwnerID,
		ConversationID:   "web:owner",
		ConversationType: "private",
		Channel:          "web",
		ActorID:          OwnerID,
		AudienceID:       OwnerID,
		Role:             "user",
		Kind:             store.EventKindMessage,
		Content:          content,
		Payload:          map[string]any{"origin": store.MessageOriginHuman},
		OccurredAt:       s.Now(),
		OccurredKnown:    true,
		TimePrecision:    store.PrecisionExact,
		RequestEventID:   requestID,
	})
	if err != nil {
		t.Fatalf("begin turn: %v", err)
	}
	return handle
}

// TestTurnLifecycleRecordsInputBeforeGeneration
// The input is durable before any model call, so a crash during generation
// leaves a real request with a failed turn and no invented answer.
func TestTurnLifecycleRecordsInputBeforeGeneration(t *testing.T) {
	s := newTestService(t)
	handle := beginTestTurn(t, s, "", "在吗")

	msgs := s.allArchiveMessages()
	if len(msgs) != 1 || msgs[0].Content != "在吗" {
		t.Fatalf("input not archived before generation: %+v", msgs)
	}
	turn, ok, err := s.st.Archive().Turn(context.Background(), handle.TurnID)
	if err != nil || !ok {
		t.Fatalf("turn not recorded: %v", err)
	}
	if turn.Status != store.TurnProcessing {
		t.Fatalf("turn status %q", turn.Status)
	}
	if turn.RequestEventID != handle.RequestEventID || turn.RequestEventID == "" {
		t.Fatalf("turn lost its request reference: %+v", turn)
	}

	if err := s.FailTurn(context.Background(), handle, store.FailureModel, context.DeadlineExceeded); err != nil {
		t.Fatal(err)
	}
	turn, _, _ = s.st.Archive().Turn(context.Background(), handle.TurnID)
	if turn.Status != store.TurnFailed {
		t.Fatalf("failed turn status %q", turn.Status)
	}
	if turn.FailureClass != store.FailureModel {
		t.Fatalf("failure class %q", turn.FailureClass)
	}
	// A failed turn has no answer. Inventing one would make the transcript lie.
	if n := len(s.allArchiveMessages()); n != 1 {
		t.Fatalf("failure invented an answer: %d messages", n)
	}
}

// TestTurnRetryIsIdempotent
// A retry references the original request instead of appending the human
// message a second time, so the transcript keeps one copy of what was said.
func TestTurnRetryIsIdempotent(t *testing.T) {
	s := newTestService(t)
	handle := beginTestTurn(t, s, "req-fixed", "同一句话")

	// The same request arrives again, as a channel retry would deliver it.
	again, err := s.BeginTurn(context.Background(), TurnInput{
		PersonID:         OwnerID,
		ConversationID:   "web:owner",
		ConversationType: "private",
		Channel:          "web",
		ActorID:          OwnerID,
		AudienceID:       OwnerID,
		Role:             "user",
		Kind:             store.EventKindMessage,
		Content:          "同一句话",
		OccurredAt:       s.Now(),
		OccurredKnown:    true,
		RequestEventID:   "req-fixed",
	})
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if !again.Replayed {
		t.Fatal("retry was not recognized as a replay")
	}
	if again.RequestEventID != handle.RequestEventID {
		t.Fatalf("retry invented a new request event: %q", again.RequestEventID)
	}
	msgs := s.allArchiveMessages()
	if len(msgs) != 1 {
		t.Fatalf("retry duplicated the human message: %d", len(msgs))
	}
	turn, _, _ := s.st.Archive().Turn(context.Background(), again.TurnID)
	if turn.Attempt < 2 {
		t.Fatalf("retry did not record an attempt: %+v", turn)
	}
	if turn.RetryOf == "" {
		t.Fatal("retry did not reference the original turn")
	}
}

// TestTurnReplyAndDeliveryAreSeparateFacts
// Generation succeeding says nothing about delivery. A failed send leaves a
// completed turn with a failed delivery record, not a second message.
func TestTurnReplyAndDeliveryAreSeparateFacts(t *testing.T) {
	s := newTestService(t)
	handle := beginTestTurn(t, s, "", "你好")
	if err := s.CompleteTurn(context.Background(), handle, TurnReply{Content: "你好呀"}); err != nil {
		t.Fatal(err)
	}
	turn, _, _ := s.st.Archive().Turn(context.Background(), handle.TurnID)
	if turn.Status != store.TurnCompleted {
		t.Fatalf("status %q", turn.Status)
	}
	if turn.DeliveryState != store.DeliveryNotAttempted {
		t.Fatalf("generation claimed a delivery outcome: %q", turn.DeliveryState)
	}

	if err := s.RecordDelivery(context.Background(), handle, store.DeliveryFailed, errString("network down")); err != nil {
		t.Fatal(err)
	}
	turn, _, _ = s.st.Archive().Turn(context.Background(), handle.TurnID)
	if turn.Status != store.TurnCompleted {
		t.Fatalf("delivery failure changed the generation status: %q", turn.Status)
	}
	if turn.DeliveryState != store.DeliveryFailed || !strings.Contains(turn.DeliveryError, "network down") {
		t.Fatalf("delivery failure not recorded: %+v", turn)
	}
	// The answer exists once. A failed delivery is not a reason to duplicate it.
	if n := len(s.allArchiveMessages()); n != 2 {
		t.Fatalf("delivery changed the transcript: %d", n)
	}
}

// TestTurnCannotBeCompletedTwice
// Completing an already finished turn is refused rather than silently
// producing a second answer.
func TestTurnCannotBeCompletedTwice(t *testing.T) {
	s := newTestService(t)
	handle := beginTestTurn(t, s, "", "只问一次")
	if err := s.CompleteTurn(context.Background(), handle, TurnReply{Content: "第一"}); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteTurn(context.Background(), handle, TurnReply{Content: "第二"}); err == nil {
		t.Fatal("second completion accepted")
	}
	for _, m := range s.allArchiveMessages() {
		if m.Content == "第二" {
			t.Fatal("refused answer was written")
		}
	}
}

// TestTurnSilenceIsNotAFailure
// Choosing not to answer is a valid outcome of a turn, not an error.
func TestTurnSilenceIsNotAFailure(t *testing.T) {
	s := newTestService(t)
	handle := beginTestTurn(t, s, "", "嗯")
	if err := s.NoReplyTurn(context.Background(), handle, "不需要回复"); err != nil {
		t.Fatal(err)
	}
	turn, _, _ := s.st.Archive().Turn(context.Background(), handle.TurnID)
	if turn.Status != store.TurnNoReply {
		t.Fatalf("status %q", turn.Status)
	}
	if turn.FailureClass != "" {
		t.Fatalf("silence recorded as a failure: %q", turn.FailureClass)
	}
	if n := len(s.allArchiveMessages()); n != 1 {
		t.Fatalf("silence wrote an answer: %d", n)
	}
}

// TestArchiveOrderDoesNotDependOnWallClock
// Two events written in the same instant still have a defined order, because
// the archive assigns the sequence rather than trusting the payload time.
func TestArchiveOrderDoesNotDependOnWallClock(t *testing.T) {
	s := newTestService(t)
	at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	for _, content := range []string{"一", "二", "三"} {
		if _, err := s.st.AppendMessage(context.Background(), store.Message{
			PeopleID: OwnerID, ConversationID: "web:owner", Role: "user", Content: content, At: at,
		}); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	for _, m := range s.allArchiveMessages() {
		got = append(got, m.Content)
	}
	if strings.Join(got, "") != "一二三" {
		t.Fatalf("archive lost write order: %v", got)
	}
}

// TestArchiveSurvivesReopen
// The archive is durable on its own: reopening reads the same events, with the
// same source versions, so a checkpoint cannot mistake them for new sources.
func TestArchiveSurvivesReopen(t *testing.T) {
	dir := t.TempDir()
	archive, err := store.NewFileArchive(dir)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 4, 2, 9, 0, 0, 0, time.UTC)
	if err := archive.WithTx(context.Background(), func(tx store.ArchiveTx) error {
		return tx.AppendEvent(store.SourceEvent{
			ID: "evt-1", PersonID: OwnerID, ConversationID: "web:owner",
			ConversationType: "private", Channel: "web", ActorID: OwnerID, PeerID: OwnerID,
			Role: "user", Kind: store.EventKindMessage, Content: "记得我",
			OccurredAt: at, RecordedAt: at, TimePrecision: store.PrecisionExact,
			LifecycleStatus: store.EventActive,
		})
	}); err != nil {
		t.Fatal(err)
	}
	before, err := archive.Events(context.Background(), store.ArchiveQuery{})
	if err != nil || len(before) != 1 {
		t.Fatalf("write: %v %d", err, len(before))
	}

	reopened, err := store.NewFileArchive(dir)
	if err != nil {
		t.Fatal(err)
	}
	after, err := reopened.Events(context.Background(), store.ArchiveQuery{})
	if err != nil || len(after) != 1 {
		t.Fatalf("reopen: %v %d", err, len(after))
	}
	if after[0].Content != "记得我" || after[0].SourceVersion == "" {
		t.Fatalf("reopened event lost its content or version: %+v", after[0])
	}
	if after[0].SourceVersion != before[0].SourceVersion {
		t.Fatal("source version changed across reopen")
	}
}

// TestSourceEditInvalidatesDependents
// Editing the source of a curated memory stops that memory from being served,
// and the archived text is the corrected one.
func TestSourceEditInvalidatesDependents(t *testing.T) {
	s := newTestService(t)
	msg := store.Message{ID: "src-1", PeopleID: "alice", ConversationID: "c1", Channel: "web", Role: "user", Content: "原来是这样"}
	if _, err := s.st.AppendMessage(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	mem, err := s.addMemory(store.Memory{
		Title: "来源事实", Body: "原来是这样", Visibility: "relationship", VisibilityPeopleID: "alice",
		PeopleIDs: []string{"alice"}, SourceIDs: []string{msg.ID}, Source: "dream:" + msg.ID, EventTime: s.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.Archive().UpdateEvent(context.Background(), msg.ID, "其实是那样"); err != nil {
		t.Fatal(err)
	}
	if err := s.invalidateMessages([]string{msg.ID}, "message_revised"); err != nil {
		t.Fatal(err)
	}
	for _, m := range s.st.Snapshot().Memories {
		if m.ID == mem.ID && memoryActive(m) {
			t.Fatal("memory derived from an edited source is still served")
		}
	}
	reopened, ok, err := s.st.Archive().Event(context.Background(), msg.ID)
	if err != nil || !ok {
		t.Fatalf("event: %v", err)
	}
	if reopened.Content != "其实是那样" {
		t.Fatalf("archive kept the old text: %q", reopened.Content)
	}
}

// TestRetractedSourceStopsBeingEvidence
// A retracted event stays readable for history but is no longer evidence.
func TestRetractedSourceStopsBeingEvidence(t *testing.T) {
	s := newTestService(t)
	msg := store.Message{ID: "src-2", PeopleID: "alice", ConversationID: "c1", Channel: "web", Role: "user", Content: "说错了"}
	if _, err := s.st.AppendMessage(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	if err := s.st.Archive().SetEventStatus(context.Background(), msg.ID, store.EventRetracted); err != nil {
		t.Fatal(err)
	}
	ev, ok, err := s.st.Archive().Event(context.Background(), msg.ID)
	if err != nil || !ok {
		t.Fatalf("retracted event vanished: %v", err)
	}
	if ev.LifecycleStatus != store.EventRetracted || ev.Content != "说错了" {
		t.Fatalf("retraction lost the record: %+v", ev)
	}
}

// TestOrdinaryWriteDoesNotGrowWithHistory
// A new turn writes its own events, not the whole conversation again. The
// persisted runtime state stays the same size however long the history gets,
// which is what makes the write cost independent of history length.
func TestOrdinaryWriteDoesNotGrowWithHistory(t *testing.T) {
	s := newTestService(t)
	for i := 0; i < 300; i++ {
		if _, err := s.st.AppendMessage(context.Background(), store.Message{
			PeopleID: OwnerID, ConversationID: "web:owner", Role: "user",
			Content: strings.Repeat("旧", 200), At: s.Now(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	beforeState, err := json.Marshal(s.st.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	beforeMsgs := len(s.allArchiveMessages())

	handle := beginTestTurn(t, s, "", "新的一句")
	if err := s.CompleteTurn(context.Background(), handle, TurnReply{Content: "嗯。"}); err != nil {
		t.Fatal(err)
	}

	afterState, err := json.Marshal(s.st.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	// The runtime state is allowed a small bookkeeping delta (turn counters),
	// but it must never absorb the conversation itself.
	if grown := len(afterState) - len(beforeState); grown > 512 {
		t.Fatalf("runtime state grew %d bytes for one turn; it is carrying history", grown)
	}
	if n := len(s.allArchiveMessages()); n != beforeMsgs+2 {
		t.Fatalf("turn wrote %d events, want 2", n-beforeMsgs)
	}
}

// errString adapts a string to an error.
type errString string

func (e errString) Error() string { return string(e) }
