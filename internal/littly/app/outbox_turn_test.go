package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

func openTurnForTest(t *testing.T, s *Service) TurnHandle {
	t.Helper()
	handle, err := s.BeginTurn(context.Background(), TurnInput{
		PersonID: OwnerID, ConversationID: "web:owner", ConversationType: "private",
		Channel: "web", ActorID: OwnerID, AudienceID: OwnerID,
		Content: "在吗", OccurredAt: time.Now().UTC(), OccurredKnown: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return handle
}

func queueTurnReply(t *testing.T, s *Service, handle TurnHandle, channel, payload string) store.Outbox {
	t.Helper()
	now := nowUTC()
	ob := store.Outbox{
		ID: store.NewID("ob"), Kind: "reply", Channel: channel, PeopleID: OwnerID,
		ConversationRef: "web:owner", DueAt: now.Add(-time.Second), Status: "queued",
		Payload: payload, RefType: "turn", RefID: handle.TurnID, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.st.Mutate(func(st *store.State) error { st.Outbox = append(st.Outbox, ob); return nil }); err != nil {
		t.Fatal(err)
	}
	return ob
}

// A delayed answer must close the turn that produced it. Otherwise the request
// stays "processing" forever even though the human received the message.
func TestDelayedReplyCompletesItsTurn(t *testing.T) {
	s := newTestService(t)
	handle := openTurnForTest(t, s)
	queueTurnReply(t, s, handle, "web", "晚点回你")

	s.tickOutbox()

	turn, ok, err := s.st.Archive().Turn(context.Background(), handle.TurnID)
	if err != nil || !ok {
		t.Fatalf("turn missing: %v", err)
	}
	if turn.Status != store.TurnCompleted {
		t.Fatalf("turn status=%q, want completed", turn.Status)
	}
	if turn.DeliveryState != store.DeliverySent {
		t.Fatalf("delivery=%q, want sent", turn.DeliveryState)
	}
	outbox := s.st.Snapshot().Outbox
	if len(outbox) != 1 || outbox[0].Status != "sent" {
		t.Fatalf("outbox=%+v", outbox)
	}
}

// A platform failure keeps the generated answer and records the failed
// delivery; the turn is closed rather than left processing.
func TestFailedChannelDeliveryKeepsAnswerAndMarksFailure(t *testing.T) {
	s := newTestService(t)
	handle := openTurnForTest(t, s)
	queueTurnReply(t, s, handle, "telegram", "这句没发出去")

	s.tickOutbox()

	turn, ok, err := s.st.Archive().Turn(context.Background(), handle.TurnID)
	if err != nil || !ok {
		t.Fatalf("turn missing: %v", err)
	}
	if turn.Status != store.TurnCompleted {
		t.Fatalf("turn status=%q, want completed", turn.Status)
	}
	if turn.DeliveryState != store.DeliveryFailed || turn.DeliveryError == "" {
		t.Fatalf("delivery=%q err=%q, want failed with reason", turn.DeliveryState, turn.DeliveryError)
	}
	if outbox := s.st.Snapshot().Outbox; len(outbox) != 1 || outbox[0].Status != "failed" {
		t.Fatalf("outbox=%+v", outbox)
	}
}

// A claim left behind by a stopped process is settled as "unknown", not
// retried: the platform may already have the message.
func TestStuckSendingBecomesUnknown(t *testing.T) {
	s := newTestService(t)
	handle := openTurnForTest(t, s)
	ob := queueTurnReply(t, s, handle, "web", "发到一半进程没了")
	if err := s.st.Mutate(func(st *store.State) error {
		for i := range st.Outbox {
			if st.Outbox[i].ID == ob.ID {
				st.Outbox[i].Status = "sending"
				st.Outbox[i].UpdatedAt = time.Now().UTC().Add(-20 * time.Minute)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	s.tickOutbox()

	outbox := s.st.Snapshot().Outbox
	if len(outbox) != 1 || outbox[0].Status != "unknown" {
		t.Fatalf("outbox=%+v, want unknown", outbox)
	}
	turn, ok, err := s.st.Archive().Turn(context.Background(), handle.TurnID)
	if err != nil || !ok {
		t.Fatalf("turn missing: %v", err)
	}
	if turn.DeliveryState != store.DeliveryUnknown {
		t.Fatalf("delivery=%q, want unknown", turn.DeliveryState)
	}
}

// A missing channel means the message never left: that is a failure the
// operator can fix. An error from an actual send attempt may still have reached
// the platform, so it is recorded as unknown and never retried blindly.
func TestDeliveryFailureClassification(t *testing.T) {
	if got := outboxFailureStatus(deliveryUnavailable("channel unavailable")); got != "failed" {
		t.Fatalf("unavailable status=%q, want failed", got)
	}
	if got := turnDeliveryState(deliveryUnavailable("channel unavailable")); got != store.DeliveryFailed {
		t.Fatalf("unavailable turn state=%q, want failed", got)
	}
	sendErr := errors.New("dial tcp: connection reset")
	if got := outboxFailureStatus(sendErr); got != "unknown" {
		t.Fatalf("send error status=%q, want unknown", got)
	}
	if got := turnDeliveryState(sendErr); got != store.DeliveryUnknown {
		t.Fatalf("send error turn state=%q, want unknown", got)
	}
}

// A proactive message that provably never left is retried a bounded number of
// times, then recorded as failed — never sent twice.
func TestProactiveOutboxRetriesUnavailableThenFails(t *testing.T) {
	s := newTestService(t)
	// A configured recipient whose channel is not connected: transient, so the
	// retry path is the one under test.
	person, err := s.EnsureContact("telegram", "12345", "收件人")
	if err != nil {
		t.Fatal(err)
	}
	now := nowUTC()
	ob := store.Outbox{
		ID: "ob-proactive", Kind: "proactive", Channel: "telegram", PeopleID: person.ID,
		ConversationRef: "telegram:owner", DueAt: now.Add(-time.Second), Status: "queued",
		Payload: "想起你", CreatedAt: now, UpdatedAt: now,
	}
	if err := s.st.Mutate(func(st *store.State) error { st.Outbox = append(st.Outbox, ob); return nil }); err != nil {
		t.Fatal(err)
	}
	status := func() (string, int, time.Time) {
		for _, o := range s.st.Snapshot().Outbox {
			if o.ID == ob.ID {
				return o.Status, o.Attempts, o.DueAt
			}
		}
		t.Fatal("outbox entry vanished")
		return "", 0, time.Time{}
	}
	for attempt := 1; attempt <= 2; attempt++ {
		s.tickOutbox()
		gotStatus, attempts, due := status()
		if gotStatus != "queued" || attempts != attempt {
			t.Fatalf("attempt %d: status=%q attempts=%d", attempt, gotStatus, attempts)
		}
		if !due.After(nowUTC()) {
			t.Fatalf("attempt %d: due=%v is not in the future", attempt, due)
		}
		// Make it due again without waiting for the backoff.
		if err := s.st.Mutate(func(st *store.State) error {
			for i := range st.Outbox {
				if st.Outbox[i].ID == ob.ID {
					st.Outbox[i].DueAt = nowUTC().Add(-time.Second)
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	s.tickOutbox()
	gotStatus, attempts, _ := status()
	if gotStatus != "failed" || attempts != outboxMaxAttempts {
		t.Fatalf("final: status=%q attempts=%d", gotStatus, attempts)
	}
	if msgs, _ := s.st.Messages(t.Context(), store.ArchiveQuery{Ascending: true}); len(msgs) != 0 {
		t.Fatalf("failed delivery archived a message: %+v", msgs)
	}
}

// A delayed reply is not retried: the answer is recorded with its delivery
// state instead of leaving the request open for minutes.
func TestDelayedReplyIsNotRetried(t *testing.T) {
	s := newTestService(t)
	handle := openTurnForTest(t, s)
	queueTurnReply(t, s, handle, "telegram", "这句发不出去")
	s.tickOutbox()
	for _, o := range s.st.Snapshot().Outbox {
		if o.Attempts != 1 || o.Status != "failed" {
			t.Fatalf("reply outbox=%+v, want one failed attempt", o)
		}
	}
}
