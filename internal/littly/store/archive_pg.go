package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PGArchive keeps the source archive in PostgreSQL. Every source event and
// every turn is an incremental row: writing one more message does not rewrite
// the history that came before it.
type PGArchive struct {
	pool *pgxpool.Pool
}

// NewPGArchive returns an archive backed by the given pool.
func NewPGArchive(pool *pgxpool.Pool) *PGArchive { return &PGArchive{pool: pool} }

// EnsureArchiveTables creates the archive tables. It is additive and safe to
// run against an existing instance: existing rows keep their data.
// sourceEventColumns is the one column list every source-event query reads.
// Keeping it in one place stops a scan from drifting out of step with the
// columns that were actually selected.
const sourceEventColumns = "id,person_id,conversation_id,conversation_type,channel,actor_id,subject_ids,participant_ids,audience_scope,audience_people_ids,role,kind,content,payload,occurred_at,recorded_at,time_precision,source_version,lifecycle_status,turn_id,reply_to,external_id,peer_id,seq"

func EnsureArchiveTables(ctx context.Context, pool *pgxpool.Pool) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS littly_source_events (
			id text PRIMARY KEY,
			person_id text NOT NULL,
			conversation_id text NOT NULL,
			conversation_type text NOT NULL DEFAULT '',
			channel text NOT NULL DEFAULT '',
			actor_id text NOT NULL DEFAULT '',
			subject_ids jsonb NOT NULL DEFAULT '[]'::jsonb,
			participant_ids jsonb NOT NULL DEFAULT '[]'::jsonb,
			audience_scope text NOT NULL DEFAULT 'unknown_scope',
			audience_people_ids jsonb NOT NULL DEFAULT '[]'::jsonb,
			role text NOT NULL DEFAULT '',
			kind text NOT NULL DEFAULT 'message',
			content text NOT NULL DEFAULT '',
			payload jsonb NOT NULL DEFAULT '{}'::jsonb,
			occurred_at timestamptz NOT NULL,
			recorded_at timestamptz NOT NULL,
			time_precision text NOT NULL DEFAULT 'exact',
			source_version text NOT NULL DEFAULT '',
			lifecycle_status text NOT NULL DEFAULT 'active',
			turn_id text NOT NULL DEFAULT '',
			reply_to text NOT NULL DEFAULT '',
			external_id text NOT NULL DEFAULT '',
			peer_id text NOT NULL DEFAULT '',
			seq bigserial
		)`,
		`CREATE TABLE IF NOT EXISTS littly_conversation_turns (
			turn_id text PRIMARY KEY,
			person_id text NOT NULL,
			conversation_id text NOT NULL,
			conversation_type text NOT NULL DEFAULT '',
			channel text NOT NULL DEFAULT '',
			actor_id text NOT NULL DEFAULT '',
			audience_id text NOT NULL DEFAULT '',
			request_event_id text NOT NULL DEFAULT '',
			assistant_event_id text NOT NULL DEFAULT '',
			status text NOT NULL DEFAULT 'processing',
			started_at timestamptz NOT NULL,
			finished_at timestamptz,
			retry_of text NOT NULL DEFAULT '',
			attempt int NOT NULL DEFAULT 1,
			failure_class text NOT NULL DEFAULT '',
			failure_message text NOT NULL DEFAULT '',
			delivery_state text NOT NULL DEFAULT 'not_attempted',
			delivery_error text NOT NULL DEFAULT '',
			decision_id text NOT NULL DEFAULT ''
		)`,
		`ALTER TABLE littly_source_events ADD COLUMN IF NOT EXISTS peer_id text NOT NULL DEFAULT ''`,
		`ALTER TABLE littly_source_events ADD COLUMN IF NOT EXISTS seq bigserial`,
		`CREATE INDEX IF NOT EXISTS littly_source_events_conversation_idx ON littly_source_events (person_id, conversation_id, seq DESC)`,
		`CREATE INDEX IF NOT EXISTS littly_source_events_recent_idx ON littly_source_events (person_id, seq DESC)`,
		`CREATE INDEX IF NOT EXISTS littly_source_events_actor_idx ON littly_source_events (person_id, actor_id, recorded_at DESC)`,
		`CREATE INDEX IF NOT EXISTS littly_source_events_participant_idx ON littly_source_events USING gin (participant_ids jsonb_path_ops)`,
		`CREATE INDEX IF NOT EXISTS littly_source_events_turn_idx ON littly_source_events (person_id, turn_id)`,
		`CREATE INDEX IF NOT EXISTS littly_conversation_turns_conversation_idx ON littly_conversation_turns (person_id, conversation_id, started_at DESC)`,
		`CREATE INDEX IF NOT EXISTS littly_conversation_turns_request_idx ON littly_conversation_turns (person_id, request_event_id)`,
		`CREATE INDEX IF NOT EXISTS littly_conversation_turns_status_idx ON littly_conversation_turns (person_id, status)`,
	}
	for _, q := range stmts {
		if _, err := pool.Exec(ctx, q); err != nil {
			return fmt.Errorf("ensure archive table: %w", err)
		}
	}
	return nil
}

// WithTx runs fn inside one PostgreSQL transaction.
func (a *PGArchive) WithTx(ctx context.Context, fn func(ArchiveTx) error) error {
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	at := &pgArchiveTx{ctx: ctx, tx: tx}
	if err := fn(at); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type pgArchiveTx struct {
	ctx context.Context
	tx  pgx.Tx
}

func (t *pgArchiveTx) AppendEvent(ev SourceEvent) error {
	if strings.TrimSpace(ev.ID) == "" {
		return errors.New("source event id is required")
	}
	// The archive owns the source version and the lifecycle default.
	if ev.LifecycleStatus == "" {
		ev.LifecycleStatus = EventActive
	}
	ev.SourceVersion = SourceVersion(ev)
	subjects, _ := json.Marshal(ev.SubjectIDs)
	participants, _ := json.Marshal(ev.ParticipantIDs)
	audience, _ := json.Marshal(ev.AudiencePeopleIDs)
	payload, _ := json.Marshal(ev.Payload)
	_, err := t.tx.Exec(t.ctx, `INSERT INTO littly_source_events
		(id,person_id,conversation_id,conversation_type,channel,actor_id,subject_ids,participant_ids,audience_scope,audience_people_ids,role,kind,content,payload,occurred_at,recorded_at,time_precision,source_version,lifecycle_status,turn_id,reply_to,external_id,peer_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23)
		ON CONFLICT (id) DO UPDATE SET
			conversation_id=EXCLUDED.conversation_id, conversation_type=EXCLUDED.conversation_type,
			channel=EXCLUDED.channel, actor_id=EXCLUDED.actor_id, subject_ids=EXCLUDED.subject_ids,
			participant_ids=EXCLUDED.participant_ids, audience_scope=EXCLUDED.audience_scope,
			audience_people_ids=EXCLUDED.audience_people_ids, role=EXCLUDED.role, kind=EXCLUDED.kind,
			content=EXCLUDED.content, payload=EXCLUDED.payload, occurred_at=EXCLUDED.occurred_at,
			recorded_at=EXCLUDED.recorded_at, time_precision=EXCLUDED.time_precision,
			source_version=EXCLUDED.source_version, lifecycle_status=EXCLUDED.lifecycle_status,
			turn_id=EXCLUDED.turn_id, reply_to=EXCLUDED.reply_to, external_id=EXCLUDED.external_id,
			peer_id=EXCLUDED.peer_id`,
		ev.ID, ev.PersonID, ev.ConversationID, ev.ConversationType, ev.Channel, ev.ActorID,
		string(subjects), string(participants), ev.AudienceScope, string(audience),
		ev.Role, ev.Kind, ev.Content, string(payload), ev.OccurredAt, ev.RecordedAt,
		ev.TimePrecision, ev.SourceVersion, ev.LifecycleStatus, ev.TurnID, ev.ReplyTo, ev.ExternalID,
		ev.PeerID)
	return err
}

func (t *pgArchiveTx) PutTurn(turn ConversationTurn) error {
	if strings.TrimSpace(turn.TurnID) == "" {
		return errors.New("turn id is required")
	}
	_, err := t.tx.Exec(t.ctx, `INSERT INTO littly_conversation_turns
		(turn_id,person_id,conversation_id,conversation_type,channel,actor_id,audience_id,request_event_id,assistant_event_id,status,started_at,finished_at,retry_of,attempt,failure_class,failure_message,delivery_state,delivery_error,decision_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)
		ON CONFLICT (turn_id) DO UPDATE SET
			conversation_id=EXCLUDED.conversation_id, conversation_type=EXCLUDED.conversation_type,
			channel=EXCLUDED.channel, actor_id=EXCLUDED.actor_id, audience_id=EXCLUDED.audience_id,
			request_event_id=EXCLUDED.request_event_id, assistant_event_id=EXCLUDED.assistant_event_id,
			status=EXCLUDED.status, started_at=EXCLUDED.started_at, finished_at=EXCLUDED.finished_at,
			retry_of=EXCLUDED.retry_of, attempt=EXCLUDED.attempt, failure_class=EXCLUDED.failure_class,
			failure_message=EXCLUDED.failure_message, delivery_state=EXCLUDED.delivery_state,
			delivery_error=EXCLUDED.delivery_error, decision_id=EXCLUDED.decision_id`,
		turn.TurnID, turn.PersonID, turn.ConversationID, turn.ConversationType, turn.Channel,
		turn.ActorID, turn.AudienceID, turn.RequestEventID, turn.AssistantEventID, turn.Status,
		turn.StartedAt, turn.FinishedAt, turn.RetryOf, turn.Attempt, turn.FailureClass,
		turn.FailureMessage, turn.DeliveryState, turn.DeliveryError, turn.DecisionID)
	return err
}

// Events returns the matching source events.
func (a *PGArchive) Events(ctx context.Context, q ArchiveQuery) ([]SourceEvent, error) {
	var sb strings.Builder
	sb.WriteString(`SELECT ` + sourceEventColumns + ` FROM littly_source_events WHERE TRUE`)
	args := []any{}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	// An empty filter field means "no filter", the same as the file archive.
	// Filtering on an empty person id would silently return nothing.
	if q.PersonID != "" {
		sb.WriteString(" AND person_id=" + arg(q.PersonID))
	}
	if q.ConversationID != "" {
		sb.WriteString(" AND conversation_id=" + arg(q.ConversationID))
	}
	if q.ConversationType != "" {
		sb.WriteString(" AND conversation_type=" + arg(q.ConversationType))
	}
	if q.Channel != "" {
		sb.WriteString(" AND channel=" + arg(q.Channel))
	}
	if q.ActorID != "" {
		sb.WriteString(" AND (actor_id=" + arg(q.ActorID) + " OR peer_id=" + arg(q.ActorID) + ")")
	}
	if q.ParticipantID != "" {
		sb.WriteString(" AND participant_ids @> " + arg(fmt.Sprintf("%q", q.ParticipantID)) + "::jsonb")
	}
	if len(q.Roles) > 0 {
		sb.WriteString(" AND role = ANY(" + arg(q.Roles) + ")")
	}
	if len(q.Kinds) > 0 {
		sb.WriteString(" AND kind = ANY(" + arg(q.Kinds) + ")")
	}
	if q.AfterSeq > 0 {
		sb.WriteString(" AND seq > " + arg(q.AfterSeq))
	}
	if !q.Since.IsZero() {
		sb.WriteString(" AND recorded_at >= " + arg(q.Since))
	}
	if !q.Until.IsZero() {
		sb.WriteString(" AND recorded_at <= " + arg(q.Until))
	}
	if q.Ascending {
		sb.WriteString(" ORDER BY seq ASC, id ASC")
	} else {
		sb.WriteString(" ORDER BY seq DESC, id DESC")
	}
	if q.Limit > 0 {
		sb.WriteString(" LIMIT " + arg(q.Limit))
	}
	rows, err := a.pool.Query(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SourceEvent
	for rows.Next() {
		var ev SourceEvent
		var subjects, participants, audience, payload []byte
		if err := rows.Scan(&ev.ID, &ev.PersonID, &ev.ConversationID, &ev.ConversationType, &ev.Channel,
			&ev.ActorID, &subjects, &participants, &ev.AudienceScope, &audience, &ev.Role, &ev.Kind,
			&ev.Content, &payload, &ev.OccurredAt, &ev.RecordedAt, &ev.TimePrecision, &ev.SourceVersion,
			&ev.LifecycleStatus, &ev.TurnID, &ev.ReplyTo, &ev.ExternalID, &ev.PeerID, &ev.Seq); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(subjects, &ev.SubjectIDs)
		_ = json.Unmarshal(participants, &ev.ParticipantIDs)
		_ = json.Unmarshal(audience, &ev.AudiencePeopleIDs)
		_ = json.Unmarshal(payload, &ev.Payload)
		out = append(out, ev)
	}
	return out, rows.Err()
}

// Event returns one source event.
func (a *PGArchive) Event(ctx context.Context, id string) (SourceEvent, bool, error) {
	rows, err := a.pool.Query(ctx, `SELECT `+sourceEventColumns+` FROM littly_source_events WHERE id=$1`, id)
	if err != nil {
		return SourceEvent{}, false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return SourceEvent{}, false, rows.Err()
	}
	var ev SourceEvent
	var subjects, participants, audience, payload []byte
	if err := rows.Scan(&ev.ID, &ev.PersonID, &ev.ConversationID, &ev.ConversationType, &ev.Channel,
		&ev.ActorID, &subjects, &participants, &ev.AudienceScope, &audience, &ev.Role, &ev.Kind,
		&ev.Content, &payload, &ev.OccurredAt, &ev.RecordedAt, &ev.TimePrecision, &ev.SourceVersion,
		&ev.LifecycleStatus, &ev.TurnID, &ev.ReplyTo, &ev.ExternalID, &ev.PeerID, &ev.Seq); err != nil {
		return SourceEvent{}, false, err
	}
	_ = json.Unmarshal(subjects, &ev.SubjectIDs)
	_ = json.Unmarshal(participants, &ev.ParticipantIDs)
	_ = json.Unmarshal(audience, &ev.AudiencePeopleIDs)
	_ = json.Unmarshal(payload, &ev.Payload)
	return ev, true, rows.Err()
}

// Turn returns one turn.
func (a *PGArchive) Turn(ctx context.Context, id string) (ConversationTurn, bool, error) {
	rows, err := a.pool.Query(ctx, `SELECT turn_id,person_id,conversation_id,conversation_type,channel,actor_id,audience_id,request_event_id,assistant_event_id,status,started_at,finished_at,retry_of,attempt,failure_class,failure_message,delivery_state,delivery_error,decision_id FROM littly_conversation_turns WHERE turn_id=$1`, id)
	if err != nil {
		return ConversationTurn{}, false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return ConversationTurn{}, false, rows.Err()
	}
	t, err := scanTurn(rows)
	return t, err == nil, err
}

// Turns returns the matching turns.
func (a *PGArchive) Turns(ctx context.Context, q TurnQuery) ([]ConversationTurn, error) {
	var sb strings.Builder
	sb.WriteString(`SELECT turn_id,person_id,conversation_id,conversation_type,channel,actor_id,audience_id,request_event_id,assistant_event_id,status,started_at,finished_at,retry_of,attempt,failure_class,failure_message,delivery_state,delivery_error,decision_id FROM littly_conversation_turns WHERE person_id=$1`)
	args := []any{q.PersonID}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if q.ConversationID != "" {
		sb.WriteString(" AND conversation_id=" + arg(q.ConversationID))
	}
	if q.RequestEventID != "" {
		sb.WriteString(" AND request_event_id=" + arg(q.RequestEventID))
	}
	if q.Status != "" {
		sb.WriteString(" AND status=" + arg(q.Status))
	}
	if !q.Since.IsZero() {
		sb.WriteString(" AND started_at >= " + arg(q.Since))
	}
	if !q.Until.IsZero() {
		sb.WriteString(" AND started_at <= " + arg(q.Until))
	}
	if q.Ascending {
		sb.WriteString(" ORDER BY started_at ASC, turn_id ASC")
	} else {
		sb.WriteString(" ORDER BY started_at DESC, turn_id DESC")
	}
	if q.Limit > 0 {
		sb.WriteString(" LIMIT " + arg(q.Limit))
	}
	rows, err := a.pool.Query(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ConversationTurn
	for rows.Next() {
		t, err := scanTurn(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

// ConversationType reports the type of a conversation.
func (a *PGArchive) ConversationType(ctx context.Context, personID, conversationID string) (string, bool, error) {
	var convType string
	err := a.pool.QueryRow(ctx, `SELECT conversation_type FROM littly_source_events WHERE person_id=$1 AND conversation_id=$2 AND conversation_type <> '' LIMIT 1`, personID, conversationID).Scan(&convType)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return convType, true, nil
}

// UpdateEvent rewrites the content of one source event and recomputes its
// source version.
func (a *PGArchive) UpdateEvent(ctx context.Context, id, content string) (SourceEvent, error) {
	ev, ok, err := a.Event(ctx, id)
	if err != nil {
		return SourceEvent{}, err
	}
	if !ok {
		return SourceEvent{}, fmt.Errorf("source event %s not found", id)
	}
	ev.Content = content
	ev.SourceVersion = SourceVersion(ev)
	ev.LifecycleStatus = EventEdited
	if err := a.WithTx(ctx, func(tx ArchiveTx) error {
		return tx.AppendEvent(ev)
	}); err != nil {
		return SourceEvent{}, err
	}
	return ev, nil
}

// SetEventStatus changes the lifecycle of one source event.
func (a *PGArchive) SetEventStatus(ctx context.Context, id, status string) error {
	_, err := a.pool.Exec(ctx, `UPDATE littly_source_events SET lifecycle_status=$2 WHERE id=$1`, id, status)
	return err
}

func scanTurn(rows rowScanner) (ConversationTurn, error) {
	var t ConversationTurn
	err := rows.Scan(&t.TurnID, &t.PersonID, &t.ConversationID, &t.ConversationType, &t.Channel,
		&t.ActorID, &t.AudienceID, &t.RequestEventID, &t.AssistantEventID, &t.Status,
		&t.StartedAt, &t.FinishedAt, &t.RetryOf, &t.Attempt, &t.FailureClass,
		&t.FailureMessage, &t.DeliveryState, &t.DeliveryError, &t.DecisionID)
	return t, err
}

// ensure time is referenced even when the file build tags change.
var _ = time.Time{}
