package store

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// pgTestStore opens a store in a dedicated schema so the test never touches an
// application's tables. It skips when no test DSN is configured.
func pgTestStore(t *testing.T) (*Store, *pgxpool.Pool, func()) {
	t.Helper()
	dsn := os.Getenv("LITTLY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("LITTLY_TEST_POSTGRES_DSN is not configured")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "test_" + NewID("lifecycle")
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	st, err := OpenPostgres(ctx, t.TempDir(), pool, "owner")
	if err != nil {
		pool.Close()
		admin.Close()
		t.Fatal(err)
	}
	cleanup := func() {
		pool.Close()
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
	}
	return st, pool, cleanup
}

// TestPostgresKeepsMemoryLifecycleFields
// The normalized mirror must not silently drop the fields that make a memory a
// plan, a dated fact or a corrected record. A schema that loses them answers a
// different question from the one that was stored.
func TestPostgresKeepsMemoryLifecycleFields(t *testing.T) {
	st, pool, cleanup := pgTestStore(t)
	defer cleanup()
	ctx := context.Background()
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	target := now.AddDate(0, 0, 2)
	validFrom := now
	validUntil := now.AddDate(0, 0, 7)

	if err := st.Mutate(func(s *State) error {
		s.Memories = []Memory{{
			ID: "mem-life", Domain: "life", Kind: "episodic", Title: "周末去看展",
			Body: "约好周末去看展", Visibility: "relationship", VisibilityPeopleID: "alice",
			PeopleIDs: []string{"alice"}, Assertion: "plan", Confidence: 0.7,
			Status: "active", EventTime: now, RecordTime: now, KnownTime: now,
			TargetTime: &target, ValidFrom: &validFrom, ValidUntil: &validUntil,
			TimePrecision: "day", EventTimeKnown: true, Version: 2,
			SourceIDs: []string{"evt-1"}, SourceVersion: "abc123",
			DerivedFrom: []string{"mem-parent"}, ConflictWith: []string{"mem-other"},
			Uncertainty: "时间只记得是周末",
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	var (
		assertion, precision, status, sourceVersion string
		eventKnown                                  bool
		version                                     int
		gotTarget, gotValidFrom, gotValidUntil      *time.Time
		peopleIDs, derivedFrom, conflictWith        []byte
	)
	if err := pool.QueryRow(ctx, `SELECT assertion, time_precision, status, source_version,
		event_time_known, version, target_time, valid_from, valid_until,
		people_ids, derived_from, conflict_with
		FROM littly_memories WHERE id=$1`, "mem-life").Scan(
		&assertion, &precision, &status, &sourceVersion, &eventKnown, &version,
		&gotTarget, &gotValidFrom, &gotValidUntil, &peopleIDs, &derivedFrom, &conflictWith,
	); err != nil {
		t.Fatal(err)
	}
	if assertion != "plan" {
		t.Fatalf("assertion lost: %q", assertion)
	}
	if precision != "day" {
		t.Fatalf("time precision lost: %q", precision)
	}
	if status != "active" || version != 2 || sourceVersion != "abc123" {
		t.Fatalf("lifecycle lost: %q v%d %q", status, version, sourceVersion)
	}
	if !eventKnown {
		t.Fatal("event_time_known lost")
	}
	if gotTarget == nil || !gotTarget.Equal(target) {
		t.Fatalf("target time lost: %v", gotTarget)
	}
	if gotValidFrom == nil || !gotValidUntil.Equal(validUntil) {
		t.Fatalf("validity window lost: %v %v", gotValidFrom, gotValidUntil)
	}
	if string(peopleIDs) != `["alice"]` {
		t.Fatalf("people ids lost: %s", peopleIDs)
	}
	if string(derivedFrom) != `["mem-parent"]` || string(conflictWith) != `["mem-other"]` {
		t.Fatalf("provenance lost: %s %s", derivedFrom, conflictWith)
	}
}

// TestPostgresSourceArchiveRoundTrip
// The archive is the online authority for raw events and turns. A restart must
// find the same events, in the same order, with the same source versions, and
// the same turn lifecycle state.
func TestPostgresSourceArchiveRoundTrip(t *testing.T) {
	st, pool, cleanup := pgTestStore(t)
	defer cleanup()
	ctx := context.Background()
	at := time.Date(2026, 6, 1, 8, 30, 0, 0, time.UTC)

	archive := st.Archive()
	if err := archive.WithTx(ctx, func(tx ArchiveTx) error {
		for _, ev := range []SourceEvent{
			{
				ID: "evt-1", PersonID: "owner", ConversationID: "web:owner",
				ConversationType: "private", Channel: "web", ActorID: "owner", PeerID: "owner",
				Role: "user", Kind: EventKindMessage, Content: "第一句",
				OccurredAt: at, RecordedAt: at, TimePrecision: PrecisionExact,
			},
			{
				ID: "evt-2", PersonID: "owner", ConversationID: "web:owner",
				ConversationType: "private", Channel: "web", ActorID: AgentSelfTestID, PeerID: "owner",
				Role: "assistant", Kind: EventKindMessage, Content: "第二句",
				OccurredAt: at, RecordedAt: at, TimePrecision: PrecisionExact, TurnID: "turn-1",
			},
		} {
			if err := tx.AppendEvent(ev); err != nil {
				return err
			}
		}
		return tx.PutTurn(ConversationTurn{
			TurnID: "turn-1", PersonID: "owner", ConversationID: "web:owner",
			ActorID: "owner", AudienceID: "owner", RequestEventID: "evt-1",
			Status: TurnCompleted, StartedAt: at, FinishedAt: &at,
			DeliveryState: DeliverySent,
		})
	}); err != nil {
		t.Fatal(err)
	}

	events, err := archive.Events(ctx, ArchiveQuery{ConversationID: "web:owner", Ascending: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatalf("archive returned %d events", len(events))
	}
	if events[0].ID != "evt-1" || events[1].ID != "evt-2" {
		t.Fatalf("write order lost: %s %s", events[0].ID, events[1].ID)
	}
	if events[0].SourceVersion == "" || events[0].SourceVersion == events[1].SourceVersion {
		t.Fatal("source versions are missing or identical across different content")
	}

	// A retry acknowledges the events, not the ordering by id.
	if _, err := pool.Exec(ctx, "SELECT 1"); err != nil {
		t.Fatal(err)
	}

	turn, ok, err := archive.Turn(ctx, "turn-1")
	if err != nil || !ok {
		t.Fatalf("turn: %v %v", err, ok)
	}
	if turn.Status != TurnCompleted || turn.RequestEventID != "evt-1" || turn.DeliveryState != DeliverySent {
		t.Fatalf("turn lifecycle lost: %+v", turn)
	}

	// Editing a source changes its version but keeps its place in the order.
	if _, err := archive.UpdateEvent(ctx, "evt-1", "改过的第一句"); err != nil {
		t.Fatal(err)
	}
	edited, err := archive.Events(ctx, ArchiveQuery{ConversationID: "web:owner", Ascending: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(edited) != 2 || edited[0].ID != "evt-1" {
		t.Fatalf("edit reordered the archive: %+v", edited)
	}
	if edited[0].Content != "改过的第一句" {
		t.Fatalf("edit lost: %q", edited[0].Content)
	}
	if edited[0].SourceVersion == events[0].SourceVersion {
		t.Fatal("edited source kept its old version")
	}
	if edited[0].LifecycleStatus != EventEdited {
		t.Fatalf("edit did not mark the lifecycle: %q", edited[0].LifecycleStatus)
	}
}

// TestPostgresConversationTypeIsReadFromArchive
// A group must be recognized as a group from the archive, not guessed from the
// identifier, so its messages are never treated as a private chat.
func TestPostgresConversationTypeIsReadFromArchive(t *testing.T) {
	st, _, cleanup := pgTestStore(t)
	defer cleanup()
	ctx := context.Background()
	at := time.Now().UTC()
	if err := st.Archive().WithTx(ctx, func(tx ArchiveTx) error {
		return tx.AppendEvent(SourceEvent{
			ID: "evt-group", PersonID: "alice", ConversationID: "snowluma:group:9",
			ConversationType: "group", Channel: "snowluma", ActorID: "alice", PeerID: "alice",
			Role: "user", Kind: EventKindMessage, Content: "群里的消息",
			OccurredAt: at, RecordedAt: at, TimePrecision: PrecisionExact,
		})
	}); err != nil {
		t.Fatal(err)
	}
	kind, ok, err := st.Archive().ConversationType(ctx, "alice", "snowluma:group:9")
	if err != nil || !ok {
		t.Fatalf("conversation type: %v %v", err, ok)
	}
	if kind != "group" {
		t.Fatalf("group read as %q", kind)
	}
	if _, ok, err := st.Archive().ConversationType(ctx, "alice", "web:unknown"); err != nil || ok {
		t.Fatalf("unknown conversation reported a type: %v %v", err, ok)
	}
}

// AgentSelfTestID mirrors the application's agent identity for archive tests.
const AgentSelfTestID = "self"

// TestPostgresProjectsRelationshipFocus
// The 1+3 positions are mirrored so another process sees the same shape and the
// database can enforce capacity. The mirror must reflect a change, not lag.
func TestPostgresProjectsRelationshipFocus(t *testing.T) {
	st, pool, cleanup := pgTestStore(t)
	defer cleanup()
	ctx := context.Background()
	now := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	if err := st.Mutate(func(s *State) error {
		s.RelationshipFocus = append(s.RelationshipFocus,
			RelationshipFocus{
				AgentID: "self", PersonID: "owner", Category: FocusPrimary,
				State: FocusActive, Origin: "manual", Locked: true,
				Revision: 1, SelectedAt: now,
			},
			RelationshipFocus{
				AgentID: "self", PersonID: "alice", Category: FocusPriority,
				State: FocusActive, Origin: "agent", Locked: false,
				Revision: 2, SelectedAt: now, Rationale: "常一起讨论项目",
				EvidenceIDs: []string{"evt-1"},
			})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM littly_relationship_focus`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("projected %d rows", count)
	}
	var category, origin, rationale string
	var locked bool
	var revision int
	if err := pool.QueryRow(ctx, `SELECT category, selection_origin, locked, revision, rationale
		FROM littly_relationship_focus WHERE person_id='alice'`).Scan(&category, &origin, &locked, &revision, &rationale); err != nil {
		t.Fatal(err)
	}
	if category != "priority" || origin != "agent" || locked || revision != 2 || rationale == "" {
		t.Fatalf("projection lost fields: %q %q %v %d %q", category, origin, locked, revision, rationale)
	}
	// The database refuses a fourth live priority regardless of the application.
	for _, id := range []string{"p1", "p2"} {
		if _, err := pool.Exec(ctx, `INSERT INTO littly_relationship_focus (agent_id,person_id,category) VALUES ('self',$1,'priority')`, id); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO littly_relationship_focus (agent_id,person_id,category) VALUES ('self','p3','priority')`); err == nil {
		t.Fatal("database allowed a fourth live priority position")
	}
}
