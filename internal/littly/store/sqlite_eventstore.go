package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// SQLiteEventStore is the local-first v3 truth store. Original observations
// and revision events are immutable rows in one shared append-only sequence;
// the current event view is a SQL projection over that log, not a second
// competing truth.
type SQLiteEventStore struct {
	db *sql.DB
}

const sqliteEventStoreSchemaVersion = 1

var sqliteEventStoreSchema = []string{
	`CREATE TABLE IF NOT EXISTS v3_event_log (
		seq INTEGER PRIMARY KEY AUTOINCREMENT,
		record_type TEXT NOT NULL,
		record_id TEXT NOT NULL,
		event_id TEXT NOT NULL,
		recorded_at INTEGER NOT NULL,
		UNIQUE(record_type, record_id)
	)`,
	`CREATE TABLE IF NOT EXISTS v3_source_events (
		id TEXT PRIMARY KEY,
		person_id TEXT NOT NULL,
		conversation_id TEXT NOT NULL,
		conversation_type TEXT NOT NULL DEFAULT '',
		channel TEXT NOT NULL DEFAULT '',
		actor_id TEXT NOT NULL DEFAULT '',
		subject_ids TEXT NOT NULL DEFAULT '[]',
		participant_ids TEXT NOT NULL DEFAULT '[]',
		audience_scope TEXT NOT NULL DEFAULT 'unknown_scope',
		audience_people_ids TEXT NOT NULL DEFAULT '[]',
		role TEXT NOT NULL,
		kind TEXT NOT NULL,
		content TEXT NOT NULL DEFAULT '',
		payload TEXT NOT NULL DEFAULT '{}',
		occurred_at INTEGER NOT NULL DEFAULT 0,
		recorded_at INTEGER NOT NULL,
		time_precision TEXT NOT NULL DEFAULT 'exact',
		source_version TEXT NOT NULL,
		lifecycle_status TEXT NOT NULL DEFAULT 'active',
		turn_id TEXT NOT NULL DEFAULT '',
		reply_to TEXT NOT NULL DEFAULT '',
		external_id TEXT NOT NULL DEFAULT '',
		peer_id TEXT NOT NULL DEFAULT '',
		request_key TEXT NOT NULL DEFAULT '',
		correlation_id TEXT NOT NULL DEFAULT '',
		seq INTEGER NOT NULL UNIQUE,
		FOREIGN KEY(seq) REFERENCES v3_event_log(seq)
	)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS v3_source_events_request_key_idx
		ON v3_source_events(request_key) WHERE request_key <> ''`,
	`CREATE INDEX IF NOT EXISTS v3_source_events_conversation_idx
		ON v3_source_events(person_id, conversation_id, seq)`,
	`CREATE INDEX IF NOT EXISTS v3_source_events_change_idx
		ON v3_source_events(person_id, seq)`,
	`CREATE TABLE IF NOT EXISTS v3_source_event_revisions (
		id TEXT PRIMARY KEY,
		event_id TEXT NOT NULL,
		revision_seq INTEGER NOT NULL,
		kind TEXT NOT NULL,
		content TEXT NOT NULL DEFAULT '',
		payload TEXT NOT NULL DEFAULT '{}',
		reason TEXT NOT NULL DEFAULT '',
		actor_id TEXT NOT NULL DEFAULT '',
		correlation_id TEXT NOT NULL DEFAULT '',
		recorded_at INTEGER NOT NULL,
		source_version TEXT NOT NULL DEFAULT '',
		seq INTEGER NOT NULL UNIQUE,
		UNIQUE(event_id, revision_seq),
		FOREIGN KEY(event_id) REFERENCES v3_source_events(id),
		FOREIGN KEY(seq) REFERENCES v3_event_log(seq)
	)`,
	`CREATE INDEX IF NOT EXISTS v3_source_event_revisions_event_idx
		ON v3_source_event_revisions(event_id, revision_seq DESC)`,
	`CREATE VIEW IF NOT EXISTS v3_source_event_current AS
		SELECT
			e.id,
			e.person_id,
			e.conversation_id,
			e.conversation_type,
			e.channel,
			e.actor_id,
			e.subject_ids,
			e.participant_ids,
			e.audience_scope,
			e.audience_people_ids,
			e.role,
			e.kind,
			CASE
				WHEN r.kind = 'tombstone' THEN ''
				WHEN r.kind = 'edit' THEN r.content
				ELSE e.content
			END AS content,
			CASE
				WHEN r.kind = 'tombstone' THEN '{}'
				WHEN r.kind = 'edit' THEN r.payload
				ELSE e.payload
			END AS payload,
			e.occurred_at,
			e.recorded_at,
			e.time_precision,
			COALESCE(NULLIF(r.source_version, ''), e.source_version) AS source_version,
			CASE
				WHEN r.kind = 'edit' THEN 'edited'
				WHEN r.kind = 'retract' THEN 'retracted'
				WHEN r.kind = 'tombstone' THEN 'deleted'
				ELSE e.lifecycle_status
			END AS lifecycle_status,
			e.turn_id,
			e.reply_to,
			e.external_id,
			e.peer_id,
			e.request_key,
			e.correlation_id,
			e.seq,
			COALESCE(r.seq, e.seq) AS change_seq
		FROM v3_source_events e
		LEFT JOIN v3_source_event_revisions r
			ON r.event_id = e.id
			AND r.revision_seq = (
				SELECT MAX(revision_seq)
				FROM v3_source_event_revisions latest
				WHERE latest.event_id = e.id
			)`,
	`CREATE TABLE IF NOT EXISTS v3_conversation_turns (
		turn_id TEXT PRIMARY KEY,
		person_id TEXT NOT NULL,
		conversation_id TEXT NOT NULL,
		conversation_type TEXT NOT NULL DEFAULT '',
		channel TEXT NOT NULL DEFAULT '',
		actor_id TEXT NOT NULL DEFAULT '',
		audience_id TEXT NOT NULL DEFAULT '',
		request_event_id TEXT NOT NULL DEFAULT '',
		assistant_event_id TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL,
		started_at INTEGER NOT NULL,
		finished_at INTEGER,
		retry_of TEXT NOT NULL DEFAULT '',
		attempt INTEGER NOT NULL DEFAULT 1,
		failure_class TEXT NOT NULL DEFAULT '',
		failure_message TEXT NOT NULL DEFAULT '',
		delivery_state TEXT NOT NULL DEFAULT 'not_attempted',
		delivery_error TEXT NOT NULL DEFAULT '',
		delivery_attempts INTEGER NOT NULL DEFAULT 0,
		next_delivery_at INTEGER,
		decision_id TEXT NOT NULL DEFAULT '',
		correlation_id TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS v3_conversation_turns_conversation_idx
		ON v3_conversation_turns(person_id, conversation_id, started_at DESC)`,
	`CREATE INDEX IF NOT EXISTS v3_conversation_turns_request_idx
		ON v3_conversation_turns(person_id, request_event_id)`,
	`CREATE INDEX IF NOT EXISTS v3_conversation_turns_status_idx
		ON v3_conversation_turns(person_id, status)`,
	`CREATE TABLE IF NOT EXISTS v3_work_contracts (
		id TEXT PRIMARY KEY,
		kind TEXT NOT NULL,
		goal TEXT NOT NULL,
		inputs TEXT NOT NULL DEFAULT '[]',
		output_artifact TEXT NOT NULL DEFAULT '',
		constraints TEXT NOT NULL DEFAULT '[]',
		done_when TEXT NOT NULL DEFAULT '[]',
		budget_tokens INTEGER NOT NULL DEFAULT 0,
		retry_cap INTEGER NOT NULL DEFAULT 0,
		retries INTEGER NOT NULL DEFAULT 0,
		escalation TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL,
		correlation_id TEXT NOT NULL DEFAULT '',
		metadata TEXT NOT NULL DEFAULT '{}',
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL,
		completed_at INTEGER
	)`,
	`CREATE INDEX IF NOT EXISTS v3_work_contracts_status_idx
		ON v3_work_contracts(status, updated_at DESC)`,
	`CREATE TABLE IF NOT EXISTS v3_change_receipts (
		seq INTEGER PRIMARY KEY AUTOINCREMENT,
		id TEXT NOT NULL UNIQUE,
		work_unit_id TEXT NOT NULL,
		correlation_id TEXT NOT NULL DEFAULT '',
		context_sources TEXT NOT NULL DEFAULT '[]',
		policy_version TEXT NOT NULL DEFAULT '',
		model_route TEXT NOT NULL DEFAULT '',
		tools_used TEXT NOT NULL DEFAULT '[]',
		verification TEXT NOT NULL DEFAULT '{}',
		retries INTEGER NOT NULL DEFAULT 0,
		cost_tokens INTEGER NOT NULL DEFAULT 0,
		artifact_ref TEXT NOT NULL DEFAULT '',
		rollback_point TEXT NOT NULL DEFAULT '',
		failure_reason TEXT NOT NULL DEFAULT '',
		outcome TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		FOREIGN KEY(work_unit_id) REFERENCES v3_work_contracts(id)
	)`,
	`CREATE INDEX IF NOT EXISTS v3_change_receipts_work_idx
		ON v3_change_receipts(work_unit_id, seq)`,
	fmt.Sprintf(`PRAGMA user_version = %d`, sqliteEventStoreSchemaVersion),
}

// OpenSQLiteEventStore opens or creates a SQLite event store at path. Use
// ":memory:" for tests. The implementation keeps one connection so write
// transactions are serialized even before SQLite locking is involved.
func OpenSQLiteEventStore(path string) (*SQLiteEventStore, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("sqlite event store path is required")
	}
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	store := &SQLiteEventStore{db: db}
	pragmas := []string{
		`PRAGMA foreign_keys = ON`,
		`PRAGMA busy_timeout = 5000`,
	}
	if path != ":memory:" {
		pragmas = append(pragmas, `PRAGMA journal_mode = WAL`)
	}
	for _, stmt := range append(pragmas, sqliteEventStoreSchema...) {
		if _, err := db.Exec(stmt); err != nil {
			db.Close()
			return nil, fmt.Errorf("ensure sqlite event store schema: %w", err)
		}
	}
	// v3 is still pre-release, but local data directories are already valuable.
	// Additive operational columns therefore get a real migration instead of
	// requiring owners to discard continuity because an early binary created the
	// table before the column existed.
	migrations := []struct{ column, definition string }{
		{"delivery_attempts", "INTEGER NOT NULL DEFAULT 0"},
		{"next_delivery_at", "INTEGER"},
	}
	for _, migration := range migrations {
		if err := ensureSQLiteColumn(db, "v3_conversation_turns", migration.column, migration.definition); err != nil {
			db.Close()
			return nil, err
		}
	}
	return store, nil
}

func ensureSQLiteColumn(db *sql.DB, table, column, definition string) error {
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return fmt.Errorf("inspect sqlite table %s: %w", table, err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if _, err := db.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, column, definition)); err != nil {
		return fmt.Errorf("migrate sqlite table %s column %s: %w", table, column, err)
	}
	return nil
}

func (s *SQLiteEventStore) Close() error { return s.db.Close() }

// WithTx runs one atomic write transaction.
func (s *SQLiteEventStore) WithTx(ctx context.Context, fn func(StoreTx) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	stx := &sqliteStoreTx{tx: tx}
	if err := fn(stx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (s *SQLiteEventStore) AppendEvents(ctx context.Context, events ...SourceEvent) ([]SourceEvent, error) {
	if len(events) == 0 {
		return nil, nil
	}
	var out []SourceEvent
	err := s.WithTx(ctx, func(tx StoreTx) error {
		var err error
		out, err = tx.AppendEvents(events...)
		return err
	})
	return out, err
}

func (s *SQLiteEventStore) AppendRevision(ctx context.Context, revision EventRevision) (EventRevision, error) {
	var out EventRevision
	err := s.WithTx(ctx, func(tx StoreTx) error {
		var err error
		out, err = tx.AppendRevision(revision)
		return err
	})
	return out, err
}

type sqliteStoreTx struct {
	tx *sql.Tx
}

func (t *sqliteStoreTx) AppendEvents(events ...SourceEvent) ([]SourceEvent, error) {
	out := make([]SourceEvent, 0, len(events))
	for _, input := range events {
		ev := normalizeSourceEvent(input)
		if err := validateSourceEvent(ev); err != nil {
			return nil, err
		}
		if existing, found, err := lookupRawSourceEvent(t.tx, ev.ID); err != nil {
			return nil, err
		} else if found {
			if !sameSemanticSourceEvent(existing, ev) {
				return nil, fmt.Errorf("%w: event id %q already exists with different semantics", ErrEventConflict, ev.ID)
			}
			out = append(out, existing)
			continue
		}
		if ev.RequestKey != "" {
			existingID, found, err := lookupEventIDByRequestKey(t.tx, ev.RequestKey)
			if err != nil {
				return nil, err
			}
			if found {
				existing, ok, err := lookupRawSourceEvent(t.tx, existingID)
				if err != nil {
					return nil, err
				}
				if !ok {
					return nil, fmt.Errorf("request key %q points at missing event %q", ev.RequestKey, existingID)
				}
				if !sameSemanticSourceEvent(existing, ev) {
					return nil, fmt.Errorf("%w: request key %q already exists with different semantics", ErrEventConflict, ev.RequestKey)
				}
				out = append(out, existing)
				continue
			}
		}
		seq, err := appendEventLog(t.tx, "event", ev.ID, ev.ID, ev.RecordedAt)
		if err != nil {
			return nil, err
		}
		ev.Seq = seq
		ev.ChangeSeq = seq
		if err := insertSourceEvent(t.tx, ev); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, nil
}

func (t *sqliteStoreTx) AppendRevision(rev EventRevision) (EventRevision, error) {
	if err := validateRevision(rev); err != nil {
		return EventRevision{}, err
	}
	if rev.Kind == RevisionEdit && rev.Payload == nil {
		rev.Payload = map[string]any{}
	}
	current, found, err := lookupCurrentSourceEvent(t.tx, rev.EventID)
	if err != nil {
		return EventRevision{}, err
	}
	if !found {
		return EventRevision{}, fmt.Errorf("%w: %q", ErrEventNotFound, rev.EventID)
	}
	switch current.LifecycleStatus {
	case EventDeleted:
		return EventRevision{}, fmt.Errorf("event %q is already tombstoned", rev.EventID)
	case EventRetracted:
		if rev.Kind != RevisionTombstone {
			return EventRevision{}, fmt.Errorf("event %q is retracted; only a stronger tombstone may follow", rev.EventID)
		}
	}
	var nextRevision int64
	if err := t.tx.QueryRow(`SELECT COALESCE(MAX(revision_seq), 0) + 1 FROM v3_source_event_revisions WHERE event_id = ?`, rev.EventID).Scan(&nextRevision); err != nil {
		return EventRevision{}, err
	}
	projected := current
	switch rev.Kind {
	case RevisionEdit:
		projected.Content = rev.Content
		projected.Payload = rev.Payload
		projected.LifecycleStatus = EventEdited
	case RevisionRetract:
		projected.LifecycleStatus = EventRetracted
	case RevisionTombstone:
		projected.Content = ""
		projected.Payload = map[string]any{}
		projected.LifecycleStatus = EventDeleted
	}
	rev.RevisionSeq = nextRevision
	rev.SourceVersion = SourceVersion(projected)
	seq, err := appendEventLog(t.tx, "revision", rev.ID, rev.EventID, rev.RecordedAt)
	if err != nil {
		return EventRevision{}, err
	}
	rev.Seq = seq
	payload := string(mustJSON(rev.Payload))
	_, err = t.tx.Exec(`INSERT INTO v3_source_event_revisions
		(id,event_id,revision_seq,kind,content,payload,reason,actor_id,correlation_id,recorded_at,source_version,seq)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		rev.ID, rev.EventID, rev.RevisionSeq, rev.Kind, rev.Content, payload, rev.Reason,
		rev.ActorID, rev.CorrelationID, timeToUnixNano(rev.RecordedAt), rev.SourceVersion, rev.Seq)
	if err != nil {
		return EventRevision{}, err
	}
	return rev, nil
}

func (t *sqliteStoreTx) PutTurn(turn ConversationTurn) error {
	if strings.TrimSpace(turn.TurnID) == "" {
		return errors.New("turn id is required")
	}
	var finished any
	if turn.FinishedAt != nil {
		finished = timeToUnixNano(*turn.FinishedAt)
	}
	_, err := t.tx.Exec(`INSERT INTO v3_conversation_turns
		(turn_id,person_id,conversation_id,conversation_type,channel,actor_id,audience_id,request_event_id,assistant_event_id,status,started_at,finished_at,retry_of,attempt,failure_class,failure_message,delivery_state,delivery_error,delivery_attempts,next_delivery_at,decision_id,correlation_id)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(turn_id) DO UPDATE SET
			person_id=excluded.person_id,
			conversation_id=excluded.conversation_id,
			conversation_type=excluded.conversation_type,
			channel=excluded.channel,
			actor_id=excluded.actor_id,
			audience_id=excluded.audience_id,
			request_event_id=excluded.request_event_id,
			assistant_event_id=excluded.assistant_event_id,
			status=excluded.status,
			started_at=excluded.started_at,
			finished_at=excluded.finished_at,
			retry_of=excluded.retry_of,
			attempt=excluded.attempt,
			failure_class=excluded.failure_class,
			failure_message=excluded.failure_message,
			delivery_state=excluded.delivery_state,
			delivery_error=excluded.delivery_error,
			delivery_attempts=excluded.delivery_attempts,
			next_delivery_at=excluded.next_delivery_at,
			decision_id=excluded.decision_id,
			correlation_id=excluded.correlation_id`,
		turn.TurnID, turn.PersonID, turn.ConversationID, turn.ConversationType, turn.Channel,
		turn.ActorID, turn.AudienceID, turn.RequestEventID, turn.AssistantEventID, turn.Status,
		timeToUnixNano(turn.StartedAt), finished, turn.RetryOf, turn.Attempt, turn.FailureClass,
		turn.FailureMessage, turn.DeliveryState, turn.DeliveryError, turn.DeliveryAttempts, nullableTimePtr(turn.NextDeliveryAt), turn.DecisionID, turn.CorrelationID)
	return err
}

func (t *sqliteStoreTx) PutWorkContract(contract WorkContract) error {
	if strings.TrimSpace(contract.ID) == "" {
		return errors.New("work contract id is required")
	}
	if strings.TrimSpace(contract.Kind) == "" {
		return errors.New("work contract kind is required")
	}
	if strings.TrimSpace(contract.Goal) == "" {
		return errors.New("work contract goal is required")
	}
	if contract.Status == "" {
		contract.Status = WorkPending
	}
	if contract.Inputs == nil {
		contract.Inputs = []string{}
	}
	if contract.Constraints == nil {
		contract.Constraints = []string{}
	}
	if contract.DoneWhen == nil {
		contract.DoneWhen = []string{}
	}
	if contract.Metadata == nil {
		contract.Metadata = map[string]any{}
	}
	if contract.CreatedAt.IsZero() || contract.UpdatedAt.IsZero() {
		return errors.New("work contract created_at and updated_at are required")
	}
	var completed any
	if contract.CompletedAt != nil {
		completed = timeToUnixNano(*contract.CompletedAt)
	}
	_, err := t.tx.Exec(`INSERT INTO v3_work_contracts
		(id,kind,goal,inputs,output_artifact,constraints,done_when,budget_tokens,retry_cap,retries,escalation,status,correlation_id,metadata,created_at,updated_at,completed_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			kind=excluded.kind,
			goal=excluded.goal,
			inputs=excluded.inputs,
			output_artifact=excluded.output_artifact,
			constraints=excluded.constraints,
			done_when=excluded.done_when,
			budget_tokens=excluded.budget_tokens,
			retry_cap=excluded.retry_cap,
			retries=excluded.retries,
			escalation=excluded.escalation,
			status=excluded.status,
			correlation_id=excluded.correlation_id,
			metadata=excluded.metadata,
			created_at=excluded.created_at,
			updated_at=excluded.updated_at,
			completed_at=excluded.completed_at`,
		contract.ID, contract.Kind, contract.Goal, string(mustJSON(contract.Inputs)), contract.OutputArtifact,
		string(mustJSON(contract.Constraints)), string(mustJSON(contract.DoneWhen)), contract.BudgetTokens,
		contract.RetryCap, contract.Retries, contract.Escalation, contract.Status, contract.CorrelationID,
		string(mustJSON(contract.Metadata)), timeToUnixNano(contract.CreatedAt), timeToUnixNano(contract.UpdatedAt), completed)
	return err
}

func (t *sqliteStoreTx) AppendWorkReceipt(receipt ChangeReceipt) error {
	if strings.TrimSpace(receipt.ID) == "" {
		return errors.New("change receipt id is required")
	}
	if strings.TrimSpace(receipt.WorkUnitID) == "" {
		return errors.New("change receipt work unit id is required")
	}
	if strings.TrimSpace(receipt.Outcome) == "" {
		return errors.New("change receipt outcome is required")
	}
	if receipt.CreatedAt.IsZero() {
		return errors.New("change receipt created_at is required")
	}
	if receipt.ContextSources == nil {
		receipt.ContextSources = []string{}
	}
	if receipt.ToolsUsed == nil {
		receipt.ToolsUsed = []string{}
	}
	if receipt.Verification == nil {
		receipt.Verification = map[string]any{}
	}
	res, err := t.tx.Exec(`INSERT INTO v3_change_receipts
		(id,work_unit_id,correlation_id,context_sources,policy_version,model_route,tools_used,verification,retries,cost_tokens,artifact_ref,rollback_point,failure_reason,outcome,created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		receipt.ID, receipt.WorkUnitID, receipt.CorrelationID, string(mustJSON(receipt.ContextSources)),
		receipt.PolicyVersion, receipt.ModelRoute, string(mustJSON(receipt.ToolsUsed)), string(mustJSON(receipt.Verification)),
		receipt.Retries, receipt.CostTokens, receipt.ArtifactRef, receipt.RollbackPoint, receipt.FailureReason,
		receipt.Outcome, timeToUnixNano(receipt.CreatedAt))
	if err != nil {
		return err
	}
	seq, err := res.LastInsertId()
	if err != nil {
		return err
	}
	receipt.Seq = seq
	return nil
}

func appendEventLog(tx *sql.Tx, recordType, recordID, eventID string, recordedAt time.Time) (int64, error) {
	res, err := tx.Exec(`INSERT INTO v3_event_log(record_type,record_id,event_id,recorded_at) VALUES (?,?,?,?)`,
		recordType, recordID, eventID, timeToUnixNano(recordedAt))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func insertSourceEvent(tx *sql.Tx, ev SourceEvent) error {
	_, err := tx.Exec(`INSERT INTO v3_source_events
		(id,person_id,conversation_id,conversation_type,channel,actor_id,subject_ids,participant_ids,audience_scope,audience_people_ids,role,kind,content,payload,occurred_at,recorded_at,time_precision,source_version,lifecycle_status,turn_id,reply_to,external_id,peer_id,request_key,correlation_id,seq)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		ev.ID, ev.PersonID, ev.ConversationID, ev.ConversationType, ev.Channel, ev.ActorID,
		string(mustJSON(ev.SubjectIDs)), string(mustJSON(ev.ParticipantIDs)), ev.AudienceScope, string(mustJSON(ev.AudiencePeopleIDs)),
		ev.Role, ev.Kind, ev.Content, string(mustJSON(ev.Payload)), timeToUnixNano(ev.OccurredAt), timeToUnixNano(ev.RecordedAt),
		ev.TimePrecision, ev.SourceVersion, ev.LifecycleStatus, ev.TurnID, ev.ReplyTo, ev.ExternalID, ev.PeerID,
		ev.RequestKey, ev.CorrelationID, ev.Seq)
	return err
}

func lookupEventIDByRequestKey(tx *sql.Tx, key string) (string, bool, error) {
	var id string
	err := tx.QueryRow(`SELECT id FROM v3_source_events WHERE request_key = ?`, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return id, true, nil
}

func lookupRawSourceEvent(tx *sql.Tx, id string) (SourceEvent, bool, error) {
	row := tx.QueryRow(`SELECT `+sqliteSourceEventColumns+`, seq AS change_seq FROM v3_source_events WHERE id = ?`, id)
	ev, err := scanSQLiteSourceEvent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return SourceEvent{}, false, nil
	}
	if err != nil {
		return SourceEvent{}, false, err
	}
	return ev, true, nil
}

func lookupCurrentSourceEvent(tx *sql.Tx, id string) (SourceEvent, bool, error) {
	row := tx.QueryRow(`SELECT `+sqliteCurrentEventColumns+` FROM v3_source_event_current WHERE id = ?`, id)
	ev, err := scanSQLiteSourceEvent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return SourceEvent{}, false, nil
	}
	if err != nil {
		return SourceEvent{}, false, err
	}
	return ev, true, nil
}

const sqliteSourceEventColumns = `id,person_id,conversation_id,conversation_type,channel,actor_id,subject_ids,participant_ids,audience_scope,audience_people_ids,role,kind,content,payload,occurred_at,recorded_at,time_precision,source_version,lifecycle_status,turn_id,reply_to,external_id,peer_id,request_key,correlation_id,seq`
const sqliteCurrentEventColumns = sqliteSourceEventColumns + `,change_seq`

type sqliteScanner interface {
	Scan(dest ...any) error
}

func scanSQLiteSourceEvent(row sqliteScanner) (SourceEvent, error) {
	var ev SourceEvent
	var subjects, participants, audience, payload string
	var occurred, recorded int64
	err := row.Scan(
		&ev.ID, &ev.PersonID, &ev.ConversationID, &ev.ConversationType, &ev.Channel, &ev.ActorID,
		&subjects, &participants, &ev.AudienceScope, &audience, &ev.Role, &ev.Kind, &ev.Content, &payload,
		&occurred, &recorded, &ev.TimePrecision, &ev.SourceVersion, &ev.LifecycleStatus, &ev.TurnID,
		&ev.ReplyTo, &ev.ExternalID, &ev.PeerID, &ev.RequestKey, &ev.CorrelationID, &ev.Seq, &ev.ChangeSeq,
	)
	if err != nil {
		return SourceEvent{}, err
	}
	ev.OccurredAt = unixNanoToTime(occurred)
	ev.RecordedAt = unixNanoToTime(recorded)
	if err := json.Unmarshal([]byte(subjects), &ev.SubjectIDs); err != nil {
		return SourceEvent{}, fmt.Errorf("decode subject ids for %q: %w", ev.ID, err)
	}
	if err := json.Unmarshal([]byte(participants), &ev.ParticipantIDs); err != nil {
		return SourceEvent{}, fmt.Errorf("decode participant ids for %q: %w", ev.ID, err)
	}
	if err := json.Unmarshal([]byte(audience), &ev.AudiencePeopleIDs); err != nil {
		return SourceEvent{}, fmt.Errorf("decode audience ids for %q: %w", ev.ID, err)
	}
	if err := json.Unmarshal([]byte(payload), &ev.Payload); err != nil {
		return SourceEvent{}, fmt.Errorf("decode payload for %q: %w", ev.ID, err)
	}
	return ev, nil
}

func (s *SQLiteEventStore) CurrentEvents(ctx context.Context, q EventQuery) ([]SourceEvent, error) {
	var sb strings.Builder
	sb.WriteString(`SELECT ` + sqliteCurrentEventColumns + ` FROM v3_source_event_current WHERE TRUE`)
	args := []any{}
	arg := func(v any) string {
		args = append(args, v)
		return "?"
	}
	if q.PersonID != "" {
		sb.WriteString(` AND person_id = ` + arg(q.PersonID))
	}
	if q.ConversationID != "" {
		sb.WriteString(` AND conversation_id = ` + arg(q.ConversationID))
	}
	if q.ConversationType != "" {
		sb.WriteString(` AND conversation_type = ` + arg(q.ConversationType))
	}
	if q.Channel != "" {
		sb.WriteString(` AND channel = ` + arg(q.Channel))
	}
	if q.ActorID != "" {
		sb.WriteString(` AND (actor_id = ` + arg(q.ActorID) + ` OR peer_id = ` + arg(q.ActorID) + `)`)
	}
	if q.ParticipantID != "" {
		sb.WriteString(` AND EXISTS (SELECT 1 FROM json_each(v3_source_event_current.participant_ids) WHERE value = ` + arg(q.ParticipantID) + `)`)
	}
	if len(q.Roles) > 0 {
		sb.WriteString(` AND role IN (` + sqlitePlaceholders(len(q.Roles)) + `)`)
		for _, role := range q.Roles {
			args = append(args, role)
		}
	}
	if len(q.Kinds) > 0 {
		sb.WriteString(` AND kind IN (` + sqlitePlaceholders(len(q.Kinds)) + `)`)
		for _, kind := range q.Kinds {
			args = append(args, kind)
		}
	}
	if q.AfterChangeSeq > 0 {
		sb.WriteString(` AND change_seq > ` + arg(q.AfterChangeSeq))
	}
	if !q.Since.IsZero() {
		sb.WriteString(` AND recorded_at >= ` + arg(timeToUnixNano(q.Since)))
	}
	if !q.Until.IsZero() {
		sb.WriteString(` AND recorded_at <= ` + arg(timeToUnixNano(q.Until)))
	}
	if !q.IncludeInactive {
		sb.WriteString(` AND lifecycle_status IN ('active','edited')`)
	}
	if q.Ascending {
		sb.WriteString(` ORDER BY change_seq ASC, id ASC`)
	} else {
		sb.WriteString(` ORDER BY change_seq DESC, id DESC`)
	}
	if q.Limit > 0 {
		sb.WriteString(` LIMIT ` + arg(q.Limit))
	}
	rows, err := s.db.QueryContext(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SourceEvent{}
	for rows.Next() {
		ev, err := scanSQLiteSourceEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (s *SQLiteEventStore) CurrentEvent(ctx context.Context, id string) (SourceEvent, bool, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+sqliteCurrentEventColumns+` FROM v3_source_event_current WHERE id = ?`, id)
	ev, err := scanSQLiteSourceEvent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return SourceEvent{}, false, nil
	}
	if err != nil {
		return SourceEvent{}, false, err
	}
	return ev, true, nil
}

func (s *SQLiteEventStore) RawEvent(ctx context.Context, id string) (SourceEvent, bool, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+sqliteSourceEventColumns+`, seq AS change_seq FROM v3_source_events WHERE id = ?`, id)
	ev, err := scanSQLiteSourceEvent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return SourceEvent{}, false, nil
	}
	if err != nil {
		return SourceEvent{}, false, err
	}
	return ev, true, nil
}

func (s *SQLiteEventStore) Revisions(ctx context.Context, eventID string) ([]EventRevision, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,event_id,revision_seq,kind,content,payload,reason,actor_id,correlation_id,recorded_at,source_version,seq
		FROM v3_source_event_revisions WHERE event_id = ? ORDER BY revision_seq ASC`, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EventRevision{}
	for rows.Next() {
		var rev EventRevision
		var payload string
		var recorded int64
		if err := rows.Scan(&rev.ID, &rev.EventID, &rev.RevisionSeq, &rev.Kind, &rev.Content, &payload,
			&rev.Reason, &rev.ActorID, &rev.CorrelationID, &recorded, &rev.SourceVersion, &rev.Seq); err != nil {
			return nil, err
		}
		rev.RecordedAt = unixNanoToTime(recorded)
		if err := json.Unmarshal([]byte(payload), &rev.Payload); err != nil {
			return nil, fmt.Errorf("decode revision payload for %q: %w", rev.ID, err)
		}
		out = append(out, rev)
	}
	return out, rows.Err()
}

func (s *SQLiteEventStore) LatestChangeSeq(ctx context.Context) (int64, error) {
	var seq sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT MAX(seq) FROM v3_event_log`).Scan(&seq); err != nil {
		return 0, err
	}
	if !seq.Valid {
		return 0, nil
	}
	return seq.Int64, nil
}

func (s *SQLiteEventStore) Turn(ctx context.Context, id string) (ConversationTurn, bool, error) {
	row := s.db.QueryRowContext(ctx, `SELECT turn_id,person_id,conversation_id,conversation_type,channel,actor_id,audience_id,request_event_id,assistant_event_id,status,started_at,finished_at,retry_of,attempt,failure_class,failure_message,delivery_state,delivery_error,delivery_attempts,next_delivery_at,decision_id,correlation_id
		FROM v3_conversation_turns WHERE turn_id = ?`, id)
	turn, err := scanSQLiteTurn(row)
	if errors.Is(err, sql.ErrNoRows) {
		return ConversationTurn{}, false, nil
	}
	if err != nil {
		return ConversationTurn{}, false, err
	}
	return turn, true, nil
}

func (s *SQLiteEventStore) Turns(ctx context.Context, q TurnQuery) ([]ConversationTurn, error) {
	var sb strings.Builder
	sb.WriteString(`SELECT turn_id,person_id,conversation_id,conversation_type,channel,actor_id,audience_id,request_event_id,assistant_event_id,status,started_at,finished_at,retry_of,attempt,failure_class,failure_message,delivery_state,delivery_error,delivery_attempts,next_delivery_at,decision_id,correlation_id FROM v3_conversation_turns WHERE TRUE`)
	args := []any{}
	arg := func(v any) string {
		args = append(args, v)
		return "?"
	}
	if q.PersonID != "" {
		sb.WriteString(` AND person_id = ` + arg(q.PersonID))
	}
	if q.ConversationID != "" {
		sb.WriteString(` AND conversation_id = ` + arg(q.ConversationID))
	}
	if q.RequestEventID != "" {
		sb.WriteString(` AND request_event_id = ` + arg(q.RequestEventID))
	}
	if q.Status != "" {
		sb.WriteString(` AND status = ` + arg(q.Status))
	}
	if !q.Since.IsZero() {
		sb.WriteString(` AND started_at >= ` + arg(timeToUnixNano(q.Since)))
	}
	if !q.Until.IsZero() {
		sb.WriteString(` AND started_at <= ` + arg(timeToUnixNano(q.Until)))
	}
	if q.Ascending {
		sb.WriteString(` ORDER BY started_at ASC, turn_id ASC`)
	} else {
		sb.WriteString(` ORDER BY started_at DESC, turn_id DESC`)
	}
	if q.Limit > 0 {
		sb.WriteString(` LIMIT ` + arg(q.Limit))
	}
	rows, err := s.db.QueryContext(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ConversationTurn{}
	for rows.Next() {
		turn, err := scanSQLiteTurn(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, turn)
	}
	return out, rows.Err()
}

func (s *SQLiteEventStore) WorkContract(ctx context.Context, id string) (WorkContract, bool, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,kind,goal,inputs,output_artifact,constraints,done_when,budget_tokens,retry_cap,retries,escalation,status,correlation_id,metadata,created_at,updated_at,completed_at
		FROM v3_work_contracts WHERE id = ?`, id)
	contract, err := scanSQLiteWorkContract(row)
	if errors.Is(err, sql.ErrNoRows) {
		return WorkContract{}, false, nil
	}
	if err != nil {
		return WorkContract{}, false, err
	}
	return contract, true, nil
}

func (s *SQLiteEventStore) WorkContracts(ctx context.Context, q WorkQuery) ([]WorkContract, error) {
	var sb strings.Builder
	sb.WriteString(`SELECT id,kind,goal,inputs,output_artifact,constraints,done_when,budget_tokens,retry_cap,retries,escalation,status,correlation_id,metadata,created_at,updated_at,completed_at FROM v3_work_contracts WHERE TRUE`)
	args := []any{}
	if q.Kind != "" {
		sb.WriteString(` AND kind = ?`)
		args = append(args, q.Kind)
	}
	if q.Status != "" {
		sb.WriteString(` AND status = ?`)
		args = append(args, q.Status)
	}
	sb.WriteString(` ORDER BY updated_at DESC, id ASC`)
	if q.Limit > 0 {
		sb.WriteString(` LIMIT ?`)
		args = append(args, q.Limit)
	}
	rows, err := s.db.QueryContext(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkContract{}
	for rows.Next() {
		contract, err := scanSQLiteWorkContract(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, contract)
	}
	return out, rows.Err()
}

func scanSQLiteWorkContract(row sqliteScanner) (WorkContract, error) {
	var contract WorkContract
	var inputs, constraints, doneWhen, metadata string
	var created, updated int64
	var completed sql.NullInt64
	err := row.Scan(&contract.ID, &contract.Kind, &contract.Goal, &inputs, &contract.OutputArtifact,
		&constraints, &doneWhen, &contract.BudgetTokens, &contract.RetryCap, &contract.Retries,
		&contract.Escalation, &contract.Status, &contract.CorrelationID, &metadata, &created, &updated, &completed)
	if err != nil {
		return WorkContract{}, err
	}
	contract.CreatedAt = unixNanoToTime(created)
	contract.UpdatedAt = unixNanoToTime(updated)
	if completed.Valid {
		t := unixNanoToTime(completed.Int64)
		contract.CompletedAt = &t
	}
	if err := json.Unmarshal([]byte(inputs), &contract.Inputs); err != nil {
		return WorkContract{}, err
	}
	if err := json.Unmarshal([]byte(constraints), &contract.Constraints); err != nil {
		return WorkContract{}, err
	}
	if err := json.Unmarshal([]byte(doneWhen), &contract.DoneWhen); err != nil {
		return WorkContract{}, err
	}
	if err := json.Unmarshal([]byte(metadata), &contract.Metadata); err != nil {
		return WorkContract{}, err
	}
	return contract, nil
}

func (s *SQLiteEventStore) WorkReceipts(ctx context.Context, workUnitID string) ([]ChangeReceipt, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT seq,id,work_unit_id,correlation_id,context_sources,policy_version,model_route,tools_used,verification,retries,cost_tokens,artifact_ref,rollback_point,failure_reason,outcome,created_at
		FROM v3_change_receipts WHERE work_unit_id = ? ORDER BY seq ASC`, workUnitID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChangeReceipt{}
	for rows.Next() {
		var receipt ChangeReceipt
		var contextSources, toolsUsed, verification string
		var created int64
		if err := rows.Scan(&receipt.Seq, &receipt.ID, &receipt.WorkUnitID, &receipt.CorrelationID,
			&contextSources, &receipt.PolicyVersion, &receipt.ModelRoute, &toolsUsed, &verification,
			&receipt.Retries, &receipt.CostTokens, &receipt.ArtifactRef, &receipt.RollbackPoint,
			&receipt.FailureReason, &receipt.Outcome, &created); err != nil {
			return nil, err
		}
		receipt.CreatedAt = unixNanoToTime(created)
		if err := json.Unmarshal([]byte(contextSources), &receipt.ContextSources); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(toolsUsed), &receipt.ToolsUsed); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(verification), &receipt.Verification); err != nil {
			return nil, err
		}
		out = append(out, receipt)
	}
	return out, rows.Err()
}

func scanSQLiteTurn(row sqliteScanner) (ConversationTurn, error) {
	var turn ConversationTurn
	var started int64
	var finished sql.NullInt64
	var nextDelivery sql.NullInt64
	err := row.Scan(&turn.TurnID, &turn.PersonID, &turn.ConversationID, &turn.ConversationType, &turn.Channel,
		&turn.ActorID, &turn.AudienceID, &turn.RequestEventID, &turn.AssistantEventID, &turn.Status,
		&started, &finished, &turn.RetryOf, &turn.Attempt, &turn.FailureClass, &turn.FailureMessage,
		&turn.DeliveryState, &turn.DeliveryError, &turn.DeliveryAttempts, &nextDelivery, &turn.DecisionID, &turn.CorrelationID)
	if err != nil {
		return ConversationTurn{}, err
	}
	turn.StartedAt = unixNanoToTime(started)
	if finished.Valid {
		t := unixNanoToTime(finished.Int64)
		turn.FinishedAt = &t
	}
	if nextDelivery.Valid {
		t := unixNanoToTime(nextDelivery.Int64)
		turn.NextDeliveryAt = &t
	}
	return turn, nil
}

func sqlitePlaceholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func sameSemanticSourceEvent(a, b SourceEvent) bool {
	return a.PersonID == b.PersonID &&
		a.ConversationID == b.ConversationID &&
		a.ConversationType == b.ConversationType &&
		a.Channel == b.Channel &&
		a.ActorID == b.ActorID &&
		jsonSame(a.SubjectIDs, b.SubjectIDs) &&
		jsonSame(a.ParticipantIDs, b.ParticipantIDs) &&
		a.AudienceScope == b.AudienceScope &&
		jsonSame(a.AudiencePeopleIDs, b.AudiencePeopleIDs) &&
		a.Role == b.Role &&
		a.Kind == b.Kind &&
		a.Content == b.Content &&
		jsonSame(a.Payload, b.Payload) &&
		timeSame(a.OccurredAt, b.OccurredAt) &&
		a.TimePrecision == b.TimePrecision &&
		a.TurnID == b.TurnID &&
		a.ReplyTo == b.ReplyTo &&
		a.ExternalID == b.ExternalID &&
		a.PeerID == b.PeerID
}

func jsonSame(a, b any) bool {
	aj, aerr := json.Marshal(a)
	bj, berr := json.Marshal(b)
	return aerr == nil && berr == nil && string(aj) == string(bj)
}

func timeSame(a, b time.Time) bool {
	if a.IsZero() || b.IsZero() {
		return a.IsZero() == b.IsZero()
	}
	return a.Equal(b)
}

func nullableTimePtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return timeToUnixNano(*t)
}

func timeToUnixNano(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UTC().UnixNano()
}

func unixNanoToTime(ns int64) time.Time {
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns).UTC()
}
