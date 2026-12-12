package store

import (
	"context"
	"os"
	"testing"
	"time"
)

func openPostgresTestStore(t *testing.T) *PostgresEventStore {
	t.Helper()
	dsn := os.Getenv("LITTLY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("LITTLY_TEST_POSTGRES_DSN not set")
	}
	store, err := OpenPostgresEventStore(dsn)
	if err != nil {
		t.Fatalf("open postgres event store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestPostgresEventStoreAppendOnlyFacts(t *testing.T) {
	events := openPostgresTestStore(t)
	ctx := context.Background()
	suffix := time.Now().UTC().Format("150405.000000000")
	id := "pg_test_" + suffix
	now := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	input := SourceEvent{
		ID: id, PersonID: "littly", ConversationID: "pg-conversation", Channel: "test",
		ActorID: "owner", PeerID: "owner", ParticipantIDs: []string{"owner"}, AudienceScope: AudienceDyadPrivate,
		AudiencePeopleIDs: []string{"owner"}, Role: "user", Kind: EventKindMessage, Content: "hello postgres",
		OccurredAt: now, RecordedAt: now,
	}
	appended, err := events.AppendEvents(ctx, input)
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	if len(appended) != 1 || appended[0].Seq == 0 {
		t.Fatalf("append wrong: %+v", appended)
	}
	current, found, err := events.CurrentEvent(ctx, id)
	if err != nil || !found || current.Content != "hello postgres" {
		t.Fatalf("current wrong: %+v found=%v err=%v", current, found, err)
	}
	revision, err := events.AppendRevision(ctx, EventRevision{
		ID: id + "_edit", EventID: id, Kind: RevisionEdit, Content: "edited postgres",
		Reason: "test", ActorID: "owner", RecordedAt: now.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("revision: %v", err)
	}
	if revision.RevisionSeq != 1 || revision.SourceVersion == "" {
		t.Fatalf("revision wrong: %+v", revision)
	}
	current, _, _ = events.CurrentEvent(ctx, id)
	if current.Content != "edited postgres" || current.LifecycleStatus != EventEdited || current.ChangeSeq != revision.Seq {
		t.Fatalf("revision projection wrong: %+v", current)
	}
	rows, err := events.CurrentEvents(ctx, EventQuery{PersonID: "littly", ParticipantID: "owner", Limit: 10})
	if err != nil || len(rows) == 0 {
		t.Fatalf("participant query wrong: %+v err=%v", rows, err)
	}

	turnID := "pg_turn_" + suffix
	err = events.WithTx(ctx, func(tx StoreTx) error {
		if err := tx.PutTurn(ConversationTurn{TurnID: turnID, PersonID: "littly", ConversationID: "pg-conversation", RequestEventID: id, Status: TurnProcessing, StartedAt: now, Attempt: 1, DeliveryState: DeliveryNotAttempted}); err != nil {
			return err
		}
		return tx.PutWorkContract(WorkContract{ID: "pg_work_" + suffix, Kind: "test", Goal: "验证 postgres work contract", DoneWhen: []string{"receipt appended"}, Status: WorkRunning, CreatedAt: now, UpdatedAt: now})
	})
	if err != nil {
		t.Fatalf("turn/contract tx: %v", err)
	}
	time.Sleep(time.Millisecond) // keep updated ordering deterministic on low-resolution clocks
	finished := now.Add(2 * time.Minute)
	err = events.WithTx(ctx, func(tx StoreTx) error {
		if err := tx.PutTurn(ConversationTurn{TurnID: turnID, PersonID: "littly", ConversationID: "pg-conversation", RequestEventID: id, AssistantEventID: id, Status: TurnCompleted, StartedAt: now, FinishedAt: &finished, Attempt: 1, DeliveryState: DeliverySent}); err != nil {
			return err
		}
		return tx.AppendWorkReceipt(ChangeReceipt{ID: "pg_receipt_" + suffix, WorkUnitID: "pg_work_" + suffix, Outcome: WorkSucceeded, CreatedAt: finished})
	})
	if err != nil {
		t.Fatalf("update/receipt tx: %v", err)
	}
	turn, found, err := events.Turn(ctx, turnID)
	if err != nil || !found || turn.Status != TurnCompleted || turn.DeliveryState != DeliverySent {
		t.Fatalf("turn wrong: %+v found=%v err=%v", turn, found, err)
	}
	receipts, err := events.WorkReceipts(ctx, "pg_work_"+suffix)
	if err != nil || len(receipts) != 1 || receipts[0].Seq == 0 {
		t.Fatalf("receipts wrong: %+v err=%v", receipts, err)
	}
}
