package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func openTestSQLiteEventStore(t *testing.T) *SQLiteEventStore {
	t.Helper()
	store, err := OpenSQLiteEventStore(filepath.Join(t.TempDir(), "littly.db"))
	if err != nil {
		t.Fatalf("open sqlite event store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func testV3Event(id string, at time.Time) SourceEvent {
	return SourceEvent{
		ID:               id,
		PersonID:         "littly",
		ConversationID:   "conv-a",
		ConversationType: "private",
		Channel:          "test",
		ActorID:          "person-a",
		PeerID:           "person-a",
		ParticipantIDs:   []string{"person-a"},
		AudienceScope:    AudienceDyadPrivate,
		AudiencePeopleIDs: []string{
			"person-a",
		},
		Role:       "user",
		Kind:       EventKindMessage,
		Content:    "hello " + id,
		OccurredAt: at,
		RecordedAt: at.Add(time.Millisecond),
	}
}

func TestSQLiteEventStoreAppendIsImmutableAndMonotonic(t *testing.T) {
	ctx := context.Background()
	store := openTestSQLiteEventStore(t)
	start := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)

	appended, err := store.AppendEvents(ctx, testV3Event("e1", start), testV3Event("e2", start.Add(time.Second)))
	if err != nil {
		t.Fatalf("append events: %v", err)
	}
	if len(appended) != 2 {
		t.Fatalf("appended len = %d", len(appended))
	}
	if appended[0].Seq == 0 || appended[1].Seq <= appended[0].Seq {
		t.Fatalf("seqs are not monotonic: %+v", appended)
	}
	if appended[0].ChangeSeq != appended[0].Seq {
		t.Fatalf("initial change seq = %d, want %d", appended[0].ChangeSeq, appended[0].Seq)
	}

	raw, found, err := store.RawEvent(ctx, "e1")
	if err != nil || !found {
		t.Fatalf("raw event found=%v err=%v", found, err)
	}
	current, found, err := store.CurrentEvent(ctx, "e1")
	if err != nil || !found {
		t.Fatalf("current event found=%v err=%v", found, err)
	}
	if raw.Content != current.Content || raw.Content == "" {
		t.Fatalf("raw/current content mismatch: %q vs %q", raw.Content, current.Content)
	}
	latest, err := store.LatestChangeSeq(ctx)
	if err != nil {
		t.Fatalf("latest change seq: %v", err)
	}
	if latest != appended[1].Seq {
		t.Fatalf("latest seq = %d, want %d", latest, appended[1].Seq)
	}
}

func TestSQLiteEventStoreIdempotentAppendDoesNotDuplicate(t *testing.T) {
	ctx := context.Background()
	store := openTestSQLiteEventStore(t)
	start := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	ev := testV3Event("e1", start)
	ev.RequestKey = "request-1"
	ev.CorrelationID = "corr-first"

	first, err := store.AppendEvents(ctx, ev)
	if err != nil {
		t.Fatalf("first append: %v", err)
	}
	retry := ev
	retry.RecordedAt = retry.RecordedAt.Add(time.Minute)
	retry.CorrelationID = "corr-retry"
	second, err := store.AppendEvents(ctx, retry)
	if err != nil {
		t.Fatalf("idempotent retry: %v", err)
	}
	if len(second) != 1 || second[0].ID != "e1" || second[0].Seq != first[0].Seq {
		t.Fatalf("idempotent retry result: %+v, first %+v", second, first)
	}
	latest, err := store.LatestChangeSeq(ctx)
	if err != nil {
		t.Fatalf("latest: %v", err)
	}
	if latest != first[0].Seq {
		t.Fatalf("retry advanced latest seq to %d, want %d", latest, first[0].Seq)
	}

	byKeyWithNewID := retry
	byKeyWithNewID.ID = "e2-generated-on-retry"
	again, err := store.AppendEvents(ctx, byKeyWithNewID)
	if err != nil {
		t.Fatalf("request-key retry with new id: %v", err)
	}
	if again[0].ID != "e1" {
		t.Fatalf("request-key retry returned id %q, want original e1", again[0].ID)
	}
}

func TestSQLiteEventStoreConflictingAppendIsAtomic(t *testing.T) {
	ctx := context.Background()
	store := openTestSQLiteEventStore(t)
	start := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	original := testV3Event("e1", start)
	if _, err := store.AppendEvents(ctx, original); err != nil {
		t.Fatalf("append original: %v", err)
	}
	conflict := original
	conflict.Content = "different"
	batch := testV3Event("batch-should-roll-back", start.Add(time.Second))
	_, err := store.AppendEvents(ctx, batch, conflict)
	if !errors.Is(err, ErrEventConflict) {
		t.Fatalf("append conflict error = %v", err)
	}
	if _, found, _ := store.RawEvent(ctx, batch.ID); found {
		t.Fatal("conflicting batch partially committed")
	}
}

func TestSQLiteEventStoreEditRevisionProjectsWithoutRewritingOriginal(t *testing.T) {
	ctx := context.Background()
	store := openTestSQLiteEventStore(t)
	start := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	ev := testV3Event("e1", start)
	appended, err := store.AppendEvents(ctx, ev)
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	originalSeq := appended[0].Seq
	originalVersion := appended[0].SourceVersion

	rev, err := store.AppendRevision(ctx, EventRevision{
		ID:            "rev-1",
		EventID:       "e1",
		Kind:          RevisionEdit,
		Content:       "corrected text",
		Payload:       map[string]any{"editor": "test"},
		Reason:        "author correction",
		RecordedAt:    start.Add(time.Hour),
		ActorID:       "person-a",
		CorrelationID: "corr-edit",
	})
	if err != nil {
		t.Fatalf("append revision: %v", err)
	}
	if rev.RevisionSeq != 1 || rev.Seq <= originalSeq {
		t.Fatalf("unexpected revision seqs: %+v original %d", rev, originalSeq)
	}

	raw, found, err := store.RawEvent(ctx, "e1")
	if err != nil || !found {
		t.Fatalf("raw: found=%v err=%v", found, err)
	}
	if raw.Content != ev.Content || raw.SourceVersion != originalVersion {
		t.Fatalf("raw original was rewritten: %+v", raw)
	}
	current, found, err := store.CurrentEvent(ctx, "e1")
	if err != nil || !found {
		t.Fatalf("current: found=%v err=%v", found, err)
	}
	if current.Content != "corrected text" || current.LifecycleStatus != EventEdited {
		t.Fatalf("current projection = %+v", current)
	}
	if current.ChangeSeq != rev.Seq || current.Seq != originalSeq {
		t.Fatalf("projection seq=%d change=%d revision=%d original=%d", current.Seq, current.ChangeSeq, rev.Seq, originalSeq)
	}
	if current.SourceVersion == originalVersion {
		t.Fatal("edited projection kept the original source version")
	}

	changes, err := store.CurrentEvents(ctx, EventQuery{PersonID: "littly", AfterChangeSeq: originalSeq, Ascending: true})
	if err != nil {
		t.Fatalf("query changes: %v", err)
	}
	if len(changes) != 1 || changes[0].ID != "e1" {
		t.Fatalf("incremental changes = %+v", changes)
	}
	revisions, err := store.Revisions(ctx, "e1")
	if err != nil {
		t.Fatalf("revisions: %v", err)
	}
	if len(revisions) != 1 || revisions[0].Reason != "author correction" {
		t.Fatalf("revision history = %+v", revisions)
	}
}

func TestSQLiteEventStoreRetractAndTombstoneVisibility(t *testing.T) {
	ctx := context.Background()
	store := openTestSQLiteEventStore(t)
	start := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	if _, err := store.AppendEvents(ctx, testV3Event("e1", start)); err != nil {
		t.Fatalf("append: %v", err)
	}
	if _, err := store.AppendRevision(ctx, EventRevision{
		ID:         "rev-retract",
		EventID:    "e1",
		Kind:       RevisionRetract,
		Reason:     "author withdrew it",
		RecordedAt: start.Add(time.Minute),
	}); err != nil {
		t.Fatalf("retract: %v", err)
	}

	visible, err := store.CurrentEvents(ctx, EventQuery{PersonID: "littly"})
	if err != nil {
		t.Fatalf("visible query: %v", err)
	}
	if len(visible) != 0 {
		t.Fatalf("retracted event stayed visible: %+v", visible)
	}
	audit, err := store.CurrentEvents(ctx, EventQuery{PersonID: "littly", IncludeInactive: true})
	if err != nil {
		t.Fatalf("audit query: %v", err)
	}
	if len(audit) != 1 || audit[0].LifecycleStatus != EventRetracted || audit[0].Content == "" {
		t.Fatalf("audit projection = %+v", audit)
	}
	if _, err := store.AppendRevision(ctx, EventRevision{
		ID:         "rev-edit-after-retract",
		EventID:    "e1",
		Kind:       RevisionEdit,
		Content:    "trying to resurrect",
		RecordedAt: start.Add(2 * time.Minute),
	}); err == nil {
		t.Fatal("edit after retract unexpectedly succeeded")
	}
	if _, err := store.AppendRevision(ctx, EventRevision{
		ID:         "rev-tombstone",
		EventID:    "e1",
		Kind:       RevisionTombstone,
		Reason:     "privacy redaction",
		RecordedAt: start.Add(3 * time.Minute),
	}); err != nil {
		t.Fatalf("tombstone after retract: %v", err)
	}
	current, found, err := store.CurrentEvent(ctx, "e1")
	if err != nil || !found {
		t.Fatalf("current: found=%v err=%v", found, err)
	}
	if current.LifecycleStatus != EventDeleted || current.Content != "" || len(current.Payload) != 0 {
		t.Fatalf("tombstone projection = %+v", current)
	}
	raw, _, _ := store.RawEvent(ctx, "e1")
	if raw.Content == "" {
		t.Fatal("tombstone erased immutable audit row")
	}
}

func TestSQLiteEventStoreTurnWritesShareTransaction(t *testing.T) {
	ctx := context.Background()
	store := openTestSQLiteEventStore(t)
	start := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	ev := testV3Event("e1", start)
	turn := ConversationTurn{
		TurnID:         "turn-1",
		PersonID:       "littly",
		ConversationID: "conv-a",
		Channel:        "test",
		ActorID:        "person-a",
		RequestEventID: "e1",
		Status:         TurnProcessing,
		StartedAt:      start,
		DeliveryState:  DeliveryNotAttempted,
		CorrelationID:  "corr-turn",
	}
	err := store.WithTx(ctx, func(tx StoreTx) error {
		if _, err := tx.AppendEvents(ev); err != nil {
			return err
		}
		return tx.PutTurn(turn)
	})
	if err != nil {
		t.Fatalf("atomic event+turn write: %v", err)
	}
	got, found, err := store.Turn(ctx, "turn-1")
	if err != nil || !found {
		t.Fatalf("turn found=%v err=%v", found, err)
	}
	if got.Status != TurnProcessing || got.CorrelationID != "corr-turn" {
		t.Fatalf("turn = %+v", got)
	}
	finished := start.Add(time.Second)
	got.Status = TurnCompleted
	got.FinishedAt = &finished
	got.DeliveryState = DeliverySent
	err = store.WithTx(ctx, func(tx StoreTx) error { return tx.PutTurn(got) })
	if err != nil {
		t.Fatalf("update turn: %v", err)
	}
	updated, _, _ := store.Turn(ctx, "turn-1")
	if updated.Status != TurnCompleted || updated.FinishedAt == nil || updated.DeliveryState != DeliverySent {
		t.Fatalf("updated turn = %+v", updated)
	}
}

func TestSQLiteEventStorePersistsAcrossReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "littly.db")
	start := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	store, err := OpenSQLiteEventStore(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	appended, err := store.AppendEvents(ctx, testV3Event("e1", start))
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	reopened, err := OpenSQLiteEventStore(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	second, err := reopened.AppendEvents(ctx, testV3Event("e2", start.Add(time.Second)))
	if err != nil {
		t.Fatalf("append after reopen: %v", err)
	}
	if second[0].Seq <= appended[0].Seq {
		t.Fatalf("seq regressed after reopen: first %+v second %+v", appended, second)
	}
}

func TestSQLiteEventStoreWorkContractAndImmutableReceipts(t *testing.T) {
	ctx := context.Background()
	store := openTestSQLiteEventStore(t)
	start := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	contract := WorkContract{
		ID:             "work-1",
		Kind:           "dream",
		Goal:           "digest the day",
		Inputs:         []string{"source_events:1-10"},
		OutputArtifact: "memory projections",
		Constraints:    []string{"dry-run writes nothing"},
		DoneWhen:       []string{"all jobs have receipts"},
		BudgetTokens:   1000,
		RetryCap:       2,
		Escalation:     "owner review",
		Status:         WorkRunning,
		CorrelationID:  "corr-work",
		CreatedAt:      start,
		UpdatedAt:      start,
	}
	err := store.WithTx(ctx, func(tx StoreTx) error {
		if err := tx.PutWorkContract(contract); err != nil {
			return err
		}
		return tx.AppendWorkReceipt(ChangeReceipt{
			ID:             "receipt-1",
			WorkUnitID:     contract.ID,
			CorrelationID:  contract.CorrelationID,
			ContextSources: []string{"source_events:1-10"},
			PolicyVersion:  "spec-v0.2",
			ModelRoute:     "fake-model",
			ToolsUsed:      []string{"memory.consolidate"},
			Verification:   map[string]any{"passed": true},
			Retries:        1,
			CostTokens:     120,
			ArtifactRef:    "memory-batch-1",
			RollbackPoint:  "seq-10",
			Outcome:        WorkSucceeded,
			CreatedAt:      start.Add(time.Minute),
		})
	})
	if err != nil {
		t.Fatalf("write contract and receipt: %v", err)
	}

	got, found, err := store.WorkContract(ctx, contract.ID)
	if err != nil || !found {
		t.Fatalf("contract found=%v err=%v", found, err)
	}
	if got.Status != WorkRunning || got.RetryCap != 2 || len(got.DoneWhen) != 1 {
		t.Fatalf("contract = %+v", got)
	}
	receipts, err := store.WorkReceipts(ctx, contract.ID)
	if err != nil {
		t.Fatalf("receipts: %v", err)
	}
	if len(receipts) != 1 || receipts[0].Seq == 0 || receipts[0].Verification["passed"] != true {
		t.Fatalf("receipts = %+v", receipts)
	}

	completed := start.Add(2 * time.Minute)
	got.Status = WorkSucceeded
	got.UpdatedAt = completed
	got.CompletedAt = &completed
	err = store.WithTx(ctx, func(tx StoreTx) error { return tx.PutWorkContract(got) })
	if err != nil {
		t.Fatalf("complete contract: %v", err)
	}
	updated, _, _ := store.WorkContract(ctx, contract.ID)
	if updated.Status != WorkSucceeded || updated.CompletedAt == nil {
		t.Fatalf("updated contract = %+v", updated)
	}
	err = store.WithTx(ctx, func(tx StoreTx) error {
		return tx.AppendWorkReceipt(ChangeReceipt{
			ID:         "receipt-1",
			WorkUnitID: contract.ID,
			Outcome:    WorkFailed,
			CreatedAt:  completed,
		})
	})
	if err == nil {
		t.Fatal("duplicate receipt id unexpectedly succeeded")
	}
	receipts, _ = store.WorkReceipts(ctx, contract.ID)
	if len(receipts) != 1 {
		t.Fatalf("duplicate receipt mutated history: %+v", receipts)
	}
}

func TestSourceEventRejectsUnknownPrecisionVocabulary(t *testing.T) {
	events := openTestSQLiteEventStore(t)
	now := time.Date(2026, 3, 8, 20, 0, 0, 0, time.UTC)
	_, err := events.AppendEvents(context.Background(), SourceEvent{ID: "bad-precision", PersonID: "littly", Role: "user", Kind: EventKindMessage, Content: "x", OccurredAt: now, RecordedAt: now, TimePrecision: "precise-ish"})
	if err == nil {
		t.Fatal("invalid time precision vocabulary was accepted")
	}
}
