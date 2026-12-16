package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// OpenPostgres stores the whole single-person state as one JSONB row keyed by
// the person id (the source of truth for runtime), and mirrors it into
// normalized littly_* tables so PostgreSQL installations are queryable.
func OpenPostgres(ctx context.Context, dir string, pool *pgxpool.Pool, personID string) (*Store, error) {
	if pool == nil {
		return Open(dir)
	}
	if err := ensureTables(ctx, pool); err != nil {
		return nil, err
	}
	if err := EnsureArchiveTables(ctx, pool); err != nil {
		return nil, err
	}
	var expected []byte
	load := func() ([]byte, error) {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var b []byte
		err := pool.QueryRow(c, `SELECT data FROM littly_state WHERE person_id=$1`, personID).Scan(&b)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		expected = append([]byte(nil), b...)
		return b, err
	}
	save := func(b []byte) error {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var st State
		if err := json.Unmarshal(b, &st); err != nil {
			return err
		}
		tx, err := pool.Begin(c)
		if err != nil {
			return err
		}
		defer tx.Rollback(c)
		var tag pgconn.CommandTag
		if len(expected) == 0 {
			tag, err = tx.Exec(c, `INSERT INTO littly_state(person_id,data) VALUES($1,$2) ON CONFLICT DO NOTHING`, personID, b)
		} else {
			tag, err = tx.Exec(c, `UPDATE littly_state SET data=$2,updated_at=now() WHERE person_id=$1 AND data=$3::jsonb`, personID, b, expected)
		}
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("state changed by another writer; reload required")
		}
		var previous State
		if len(expected) > 0 {
			if err := json.Unmarshal(expected, &previous); err != nil {
				return err
			}
		}
		if err := syncDomain(c, tx, personID, st, previous); err != nil {
			return err
		}
		if err := tx.Commit(c); err != nil {
			return err
		}
		expected = append([]byte(nil), b...)
		return nil
	}
	return openWithArchive(dir, load, save, NewPGArchive(pool))
}

func ensureTables(ctx context.Context, pool *pgxpool.Pool) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS littly_state (person_id text PRIMARY KEY, data jsonb NOT NULL, updated_at timestamptz NOT NULL DEFAULT now())`,
		`CREATE TABLE IF NOT EXISTS littly_people (id text PRIMARY KEY, person_id text NOT NULL, display_name text NOT NULL, tier text NOT NULL, relationship text NOT NULL, closeness int NOT NULL DEFAULT 0, important boolean NOT NULL DEFAULT false, brief text NOT NULL DEFAULT '', card_mode text NOT NULL DEFAULT 'full', interaction_count int NOT NULL DEFAULT 0, last_interaction_at timestamptz, archived_at timestamptz, updated_at timestamptz NOT NULL DEFAULT now())`,
		`CREATE TABLE IF NOT EXISTS littly_memories (id text PRIMARY KEY, person_id text NOT NULL, domain text NOT NULL, kind text NOT NULL, title text NOT NULL DEFAULT '', body text NOT NULL DEFAULT '', event_time timestamptz NOT NULL, record_time timestamptz NOT NULL, importance int NOT NULL DEFAULT 3, visibility text NOT NULL DEFAULT 'public', visibility_people_id text, source text NOT NULL DEFAULT '', vault_path text NOT NULL DEFAULT '')`,
		`CREATE TABLE IF NOT EXISTS littly_activities (id text PRIMARY KEY, person_id text NOT NULL, kind text NOT NULL, title text NOT NULL, status text NOT NULL, progress int NOT NULL DEFAULT 0, started_at timestamptz, ended_at timestamptz, summary text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now())`,
		`CREATE TABLE IF NOT EXISTS littly_artifacts (id text PRIMARY KEY, person_id text NOT NULL, activity_id text, kind text NOT NULL, title text NOT NULL DEFAULT '', path text NOT NULL DEFAULT '', bytes bigint NOT NULL DEFAULT 0, created_at timestamptz NOT NULL DEFAULT now())`,
		`CREATE TABLE IF NOT EXISTS littly_heartbeats (id text PRIMARY KEY, person_id text NOT NULL, kind text NOT NULL, due_at timestamptz NOT NULL, reason text NOT NULL DEFAULT '', status text NOT NULL, noop_count int NOT NULL DEFAULT 0, created_at timestamptz NOT NULL DEFAULT now(), fired_at timestamptz)`,
		`CREATE TABLE IF NOT EXISTS littly_heartbeat_runs (id text PRIMARY KEY, person_id text NOT NULL, heartbeat_id text, kind text NOT NULL, started_at timestamptz NOT NULL, ended_at timestamptz, outcome text NOT NULL DEFAULT '', notify boolean, summary text NOT NULL DEFAULT '', next_due_at timestamptz, next_reason text NOT NULL DEFAULT '', error text NOT NULL DEFAULT '')`,
		`CREATE TABLE IF NOT EXISTS littly_reply_decisions (id text PRIMARY KEY, person_id text NOT NULL, people_id text, channel text NOT NULL DEFAULT '', action text NOT NULL, reason text NOT NULL DEFAULT '', decided_at timestamptz NOT NULL, sent_at timestamptz, outcome text NOT NULL DEFAULT '')`,
		`CREATE TABLE IF NOT EXISTS littly_outbox (id text PRIMARY KEY, person_id text NOT NULL, kind text NOT NULL, channel text NOT NULL DEFAULT '', people_id text, due_at timestamptz NOT NULL, status text NOT NULL DEFAULT 'queued', payload text NOT NULL DEFAULT '', attempts int NOT NULL DEFAULT 0, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now())`,
		`CREATE TABLE IF NOT EXISTS littly_events (id text PRIMARY KEY, person_id text NOT NULL, at timestamptz NOT NULL, kind text NOT NULL, title text NOT NULL DEFAULT '', detail text NOT NULL DEFAULT '', people_id text, activity_id text)`,
		`CREATE TABLE IF NOT EXISTS littly_diaries (id text PRIMARY KEY, person_id text NOT NULL, day text NOT NULL, content text NOT NULL DEFAULT '', mood text NOT NULL DEFAULT '', summary text NOT NULL DEFAULT '', at timestamptz NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS littly_dreams (id text PRIMARY KEY, person_id text NOT NULL, started_at timestamptz NOT NULL, ended_at timestamptz, status text NOT NULL, summary text NOT NULL DEFAULT '')`,
		// Additive compatibility migration: existing instances keep their rows.
		`ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS known_time timestamptz`,
		`ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS source_ids jsonb NOT NULL DEFAULT '[]'::jsonb`,
		`ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS source_version text NOT NULL DEFAULT ''`,
		`ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS version int NOT NULL DEFAULT 1`,
		`ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active'`,
		`ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS superseded_by text`,
		`ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS assertion text NOT NULL DEFAULT 'event'`,
		`ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS confidence double precision NOT NULL DEFAULT 0.8`,
		`ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS uncertainty text NOT NULL DEFAULT ''`,
		`ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS derived_from jsonb NOT NULL DEFAULT '[]'::jsonb`,
		// The 1+3 relationship shape. Capacity and uniqueness are enforced by
		// indexes and a trigger, not by the caller's good behaviour.
		`CREATE TABLE IF NOT EXISTS littly_relationship_focus (
			agent_id text NOT NULL, person_id text NOT NULL, category text NOT NULL,
			state text NOT NULL DEFAULT 'active', selection_origin text NOT NULL DEFAULT 'manual',
			locked boolean NOT NULL DEFAULT false, revision int NOT NULL DEFAULT 1,
			selected_at timestamptz NOT NULL DEFAULT now(), reviewed_at timestamptz,
			last_changed_at timestamptz, rationale text NOT NULL DEFAULT '',
			rationale_evidence_ids jsonb NOT NULL DEFAULT '[]'::jsonb,
			updated_at timestamptz NOT NULL DEFAULT now(),
			PRIMARY KEY (agent_id, person_id))`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_littly_focus_one_primary ON littly_relationship_focus (agent_id) WHERE category = 'primary'`,
		`CREATE INDEX IF NOT EXISTS ix_littly_focus_live ON littly_relationship_focus (agent_id, category, state)`,
		// Capacity and the primary guard must exist in a database built by the
		// application too, not only in one built by the migration. Without this
		// the two schemas differ and the guarantee depends on how the database
		// was created.
		`CREATE OR REPLACE FUNCTION littly_focus_enforce_capacity() RETURNS trigger AS $$
		DECLARE live_priority int;
		BEGIN
			IF NEW.category <> 'priority' OR NEW.state = 'dormant' THEN
				RETURN NEW;
			END IF;
			SELECT count(*) INTO live_priority FROM littly_relationship_focus
				WHERE agent_id = NEW.agent_id AND category = 'priority'
					AND state <> 'dormant' AND person_id <> NEW.person_id;
			IF live_priority >= 3 THEN
				RAISE EXCEPTION 'littly_relationship_focus: at most three live priority positions (agent %)', NEW.agent_id
					USING ERRCODE = 'check_violation';
			END IF;
			RETURN NEW;
		END;
		$$ LANGUAGE plpgsql`,
		`CREATE OR REPLACE FUNCTION littly_focus_primary_is_single() RETURNS trigger AS $$
		BEGIN
			IF NEW.category = 'primary' AND NEW.state = 'dormant' THEN
				RAISE EXCEPTION 'littly_relationship_focus: the primary position cannot be dormant'
					USING ERRCODE = 'check_violation';
			END IF;
			RETURN NEW;
		END;
		$$ LANGUAGE plpgsql`,
		`DROP TRIGGER IF EXISTS trg_littly_focus_capacity ON littly_relationship_focus`,
		`CREATE TRIGGER trg_littly_focus_capacity BEFORE INSERT OR UPDATE ON littly_relationship_focus
			FOR EACH ROW EXECUTE FUNCTION littly_focus_enforce_capacity()`,
		`DROP TRIGGER IF EXISTS trg_littly_focus_primary ON littly_relationship_focus`,
		`CREATE TRIGGER trg_littly_focus_primary BEFORE INSERT OR UPDATE ON littly_relationship_focus
			FOR EACH ROW EXECUTE FUNCTION littly_focus_primary_is_single()`,
		`ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS conflict_with jsonb NOT NULL DEFAULT '[]'::jsonb`,
		// A plan needs its target time and its validity window, otherwise the
		// mirror cannot answer "was this a plan, and for when".
		`ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS target_time timestamptz`,
		`ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS valid_from timestamptz`,
		`ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS valid_until timestamptz`,
		`ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS time_precision text NOT NULL DEFAULT ''`,
		`ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS event_time_known boolean NOT NULL DEFAULT true`,
		`ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS people_ids jsonb NOT NULL DEFAULT '[]'::jsonb`,
		`ALTER TABLE littly_heartbeat_runs ADD COLUMN IF NOT EXISTS private_access boolean NOT NULL DEFAULT false`,
		`ALTER TABLE littly_heartbeat_runs ADD COLUMN IF NOT EXISTS notify_suppressed boolean NOT NULL DEFAULT false`,
	}
	for _, q := range stmts {
		if _, err := pool.Exec(ctx, q); err != nil {
			return fmt.Errorf("ensure %s: %w", q[:40], err)
		}
	}
	return nil
}

func syncDomain(ctx context.Context, tx pgx.Tx, personID string, st, previous State) error {
	tables := map[string][]string{}

	oldPeople := map[string]string{}
	for _, row := range previous.People {
		b, _ := json.Marshal(row)
		oldPeople[row.ID] = string(b)
	}
	tables["littly_people"] = []string{}
	for _, p := range st.People {
		tables["littly_people"] = append(tables["littly_people"], p.ID)
		if b, err := json.Marshal(p); err != nil {
			return err
		} else if oldPeople[p.ID] == string(b) {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO littly_people (id,person_id,display_name,tier,relationship,closeness,important,brief,card_mode,interaction_count,last_interaction_at,archived_at,updated_at)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,now()) ON CONFLICT (id) DO UPDATE SET display_name=EXCLUDED.display_name,tier=EXCLUDED.tier,relationship=EXCLUDED.relationship,closeness=EXCLUDED.closeness,important=EXCLUDED.important,brief=EXCLUDED.brief,card_mode=EXCLUDED.card_mode,interaction_count=EXCLUDED.interaction_count,last_interaction_at=EXCLUDED.last_interaction_at,archived_at=EXCLUDED.archived_at,updated_at=EXCLUDED.updated_at WHERE littly_people.person_id=EXCLUDED.person_id`, p.ID, personID, p.DisplayName, p.Tier, p.Relationship, p.Closeness, p.Important, p.Brief, p.CardMode, p.InteractionCount, p.LastInteractionAt, p.ArchivedAt); err != nil {
			return err
		}
	}
	oldMemories := map[string]string{}
	for _, row := range previous.Memories {
		b, _ := json.Marshal(row)
		oldMemories[row.ID] = string(b)
	}
	tables["littly_memories"] = []string{}
	for _, m := range st.Memories {
		tables["littly_memories"] = append(tables["littly_memories"], m.ID)
		if b, err := json.Marshal(m); err != nil {
			return err
		} else if oldMemories[m.ID] == string(b) {
			continue
		}
		sourceIDs, _ := json.Marshal(m.SourceIDs)
		derivedFrom, _ := json.Marshal(m.DerivedFrom)
		conflictWith, _ := json.Marshal(m.ConflictWith)
		peopleIDs, _ := json.Marshal(m.PeopleIDs)
		if _, err := tx.Exec(ctx, `INSERT INTO littly_memories (id,person_id,domain,kind,title,body,event_time,record_time,importance,visibility,visibility_people_id,source,vault_path,known_time,source_ids,source_version,version,status,superseded_by,assertion,confidence,uncertainty,derived_from,conflict_with,target_time,valid_from,valid_until,time_precision,event_time_known,people_ids)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30) ON CONFLICT (id) DO UPDATE SET domain=EXCLUDED.domain,kind=EXCLUDED.kind,title=EXCLUDED.title,body=EXCLUDED.body,event_time=EXCLUDED.event_time,record_time=EXCLUDED.record_time,importance=EXCLUDED.importance,visibility=EXCLUDED.visibility,visibility_people_id=EXCLUDED.visibility_people_id,source=EXCLUDED.source,vault_path=EXCLUDED.vault_path,known_time=EXCLUDED.known_time,source_ids=EXCLUDED.source_ids,source_version=EXCLUDED.source_version,version=EXCLUDED.version,status=EXCLUDED.status,superseded_by=EXCLUDED.superseded_by,assertion=EXCLUDED.assertion,confidence=EXCLUDED.confidence,uncertainty=EXCLUDED.uncertainty,derived_from=EXCLUDED.derived_from,conflict_with=EXCLUDED.conflict_with,target_time=EXCLUDED.target_time,valid_from=EXCLUDED.valid_from,valid_until=EXCLUDED.valid_until,time_precision=EXCLUDED.time_precision,event_time_known=EXCLUDED.event_time_known,people_ids=EXCLUDED.people_ids WHERE littly_memories.person_id=EXCLUDED.person_id`, m.ID, personID, m.Domain, m.Kind, m.Title, m.Body, m.EventTime, m.RecordTime, m.Importance, m.Visibility, nullStr(m.VisibilityPeopleID), m.Source, m.VaultPath, m.KnownTime, string(sourceIDs), m.SourceVersion, m.Version, m.Status, nullStr(m.SupersededBy), m.Assertion, m.Confidence, m.Uncertainty, string(derivedFrom), string(conflictWith), m.TargetTime, m.ValidFrom, m.ValidUntil, m.TimePrecision, m.EventTimeKnown, string(peopleIDs)); err != nil {
			return err
		}
	}
	// The relationship positions are projected so another process sees the same
	// 1+3 shape. The runtime state stays authoritative for reads; this mirror is
	// what lets the database enforce capacity across processes.
	if _, err := tx.Exec(ctx, `DELETE FROM littly_relationship_focus WHERE agent_id=$1`, "self"); err != nil {
		return err
	}
	// The mirror must always satisfy the capacity constraint. The service already
	// refuses a fourth position, so more than three live priorities can only come
	// from an older file; projecting the first three keeps the mirror valid
	// instead of making every later write fail.
	live := 0
	for _, f := range st.RelationshipFocus {
		if f.PersonID == "" {
			continue
		}
		if f.Category == FocusPriority && f.State != FocusDormant {
			if live >= 3 {
				continue
			}
			live++
		}
		agent := f.AgentID
		if agent == "" {
			agent = "self"
		}
		category := f.Category
		if category == "" {
			category = FocusPriority
		}
		state := f.State
		if state == "" {
			state = FocusActive
		}
		evidence, _ := json.Marshal(f.EvidenceIDs)
		if _, err := tx.Exec(ctx, `INSERT INTO littly_relationship_focus
			(agent_id,person_id,category,state,selection_origin,locked,revision,selected_at,reviewed_at,last_changed_at,rationale,rationale_evidence_ids,updated_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,COALESCE($8,now()),$9,$10,$11,$12,now())
			ON CONFLICT (agent_id,person_id) DO UPDATE SET
				category=EXCLUDED.category, state=EXCLUDED.state,
				selection_origin=EXCLUDED.selection_origin, locked=EXCLUDED.locked,
				revision=EXCLUDED.revision, selected_at=EXCLUDED.selected_at,
				reviewed_at=EXCLUDED.reviewed_at, last_changed_at=EXCLUDED.last_changed_at,
				rationale=EXCLUDED.rationale,
				rationale_evidence_ids=EXCLUDED.rationale_evidence_ids, updated_at=now()`,
			agent, f.PersonID, string(category), string(state), f.Origin,
			f.Locked, f.Revision, nullableTime(f.SelectedAt), nullableTime(f.ReviewedAt),
			nullableTime(f.ChangedAt), f.Rationale, string(evidence)); err != nil {
			return fmt.Errorf("project relationship focus: %w", err)
		}
	}
	oldActivities := map[string]string{}
	for _, row := range previous.Activities {
		b, _ := json.Marshal(row)
		oldActivities[row.ID] = string(b)
	}
	tables["littly_activities"] = []string{}
	for _, a := range st.Activities {
		tables["littly_activities"] = append(tables["littly_activities"], a.ID)
		if b, err := json.Marshal(a); err != nil {
			return err
		} else if oldActivities[a.ID] == string(b) {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO littly_activities (id,person_id,kind,title,status,progress,started_at,ended_at,summary,updated_at)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,now()) ON CONFLICT (id) DO UPDATE SET kind=EXCLUDED.kind,title=EXCLUDED.title,status=EXCLUDED.status,progress=EXCLUDED.progress,started_at=EXCLUDED.started_at,ended_at=EXCLUDED.ended_at,summary=EXCLUDED.summary,updated_at=EXCLUDED.updated_at WHERE littly_activities.person_id=EXCLUDED.person_id`, a.ID, personID, a.Kind, a.Title, a.Status, a.Progress, a.StartedAt, a.EndedAt, a.Summary); err != nil {
			return err
		}
	}
	oldArtifacts := map[string]string{}
	for _, row := range previous.Artifacts {
		b, _ := json.Marshal(row)
		oldArtifacts[row.ID] = string(b)
	}
	tables["littly_artifacts"] = []string{}
	for _, a := range st.Artifacts {
		tables["littly_artifacts"] = append(tables["littly_artifacts"], a.ID)
		if b, err := json.Marshal(a); err != nil {
			return err
		} else if oldArtifacts[a.ID] == string(b) {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO littly_artifacts (id,person_id,activity_id,kind,title,path,bytes,created_at)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT (id) DO UPDATE SET activity_id=EXCLUDED.activity_id,kind=EXCLUDED.kind,title=EXCLUDED.title,path=EXCLUDED.path,bytes=EXCLUDED.bytes,created_at=EXCLUDED.created_at WHERE littly_artifacts.person_id=EXCLUDED.person_id`, a.ID, personID, nullStr(a.ActivityID), a.Kind, a.Title, a.Path, a.Bytes, a.CreatedAt); err != nil {
			return err
		}
	}
	oldHeartbeats := map[string]string{}
	for _, row := range previous.Heartbeats {
		b, _ := json.Marshal(row)
		oldHeartbeats[row.ID] = string(b)
	}
	tables["littly_heartbeats"] = []string{}
	for _, h := range st.Heartbeats {
		tables["littly_heartbeats"] = append(tables["littly_heartbeats"], h.ID)
		if b, err := json.Marshal(h); err != nil {
			return err
		} else if oldHeartbeats[h.ID] == string(b) {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO littly_heartbeats (id,person_id,kind,due_at,reason,status,noop_count,created_at,fired_at)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT (id) DO UPDATE SET kind=EXCLUDED.kind,due_at=EXCLUDED.due_at,reason=EXCLUDED.reason,status=EXCLUDED.status,noop_count=EXCLUDED.noop_count,created_at=EXCLUDED.created_at,fired_at=EXCLUDED.fired_at WHERE littly_heartbeats.person_id=EXCLUDED.person_id`, h.ID, personID, h.Kind, h.DueAt, h.Reason, h.Status, h.NoopCount, h.CreatedAt, h.FiredAt); err != nil {
			return err
		}
	}
	oldHeartbeatRuns := map[string]string{}
	for _, row := range previous.HeartbeatRuns {
		b, _ := json.Marshal(row)
		oldHeartbeatRuns[row.ID] = string(b)
	}
	tables["littly_heartbeat_runs"] = []string{}
	for _, r := range st.HeartbeatRuns {
		tables["littly_heartbeat_runs"] = append(tables["littly_heartbeat_runs"], r.ID)
		if b, err := json.Marshal(r); err != nil {
			return err
		} else if oldHeartbeatRuns[r.ID] == string(b) {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO littly_heartbeat_runs (id,person_id,heartbeat_id,kind,started_at,ended_at,outcome,notify,summary,next_due_at,next_reason,error,private_access,notify_suppressed)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) ON CONFLICT (id) DO UPDATE SET heartbeat_id=EXCLUDED.heartbeat_id,kind=EXCLUDED.kind,started_at=EXCLUDED.started_at,ended_at=EXCLUDED.ended_at,outcome=EXCLUDED.outcome,notify=EXCLUDED.notify,summary=EXCLUDED.summary,next_due_at=EXCLUDED.next_due_at,next_reason=EXCLUDED.next_reason,error=EXCLUDED.error,private_access=EXCLUDED.private_access,notify_suppressed=EXCLUDED.notify_suppressed WHERE littly_heartbeat_runs.person_id=EXCLUDED.person_id`, r.ID, personID, nullStr(r.HeartbeatID), r.Kind, r.StartedAt, r.EndedAt, r.Outcome, r.Notify, r.Summary, r.NextDueAt, r.NextReason, r.Error, r.PrivateAccess, r.NotifySuppressed); err != nil {
			return err
		}
	}
	oldReplyDecisions := map[string]string{}
	for _, row := range previous.ReplyDecisions {
		b, _ := json.Marshal(row)
		oldReplyDecisions[row.ID] = string(b)
	}
	tables["littly_reply_decisions"] = []string{}
	for _, d := range st.ReplyDecisions {
		tables["littly_reply_decisions"] = append(tables["littly_reply_decisions"], d.ID)
		if b, err := json.Marshal(d); err != nil {
			return err
		} else if oldReplyDecisions[d.ID] == string(b) {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO littly_reply_decisions (id,person_id,people_id,channel,action,reason,decided_at,sent_at,outcome)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT (id) DO UPDATE SET people_id=EXCLUDED.people_id,channel=EXCLUDED.channel,action=EXCLUDED.action,reason=EXCLUDED.reason,decided_at=EXCLUDED.decided_at,sent_at=EXCLUDED.sent_at,outcome=EXCLUDED.outcome WHERE littly_reply_decisions.person_id=EXCLUDED.person_id`, d.ID, personID, nullStr(d.PeopleID), d.Channel, d.Action, d.Reason, d.DecidedAt, d.SentAt, d.Outcome); err != nil {
			return err
		}
	}
	oldOutbox := map[string]string{}
	for _, row := range previous.Outbox {
		b, _ := json.Marshal(row)
		oldOutbox[row.ID] = string(b)
	}
	tables["littly_outbox"] = []string{}
	for _, o := range st.Outbox {
		tables["littly_outbox"] = append(tables["littly_outbox"], o.ID)
		if b, err := json.Marshal(o); err != nil {
			return err
		} else if oldOutbox[o.ID] == string(b) {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO littly_outbox (id,person_id,kind,channel,people_id,due_at,status,payload,attempts,created_at,updated_at)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,now()) ON CONFLICT (id) DO UPDATE SET kind=EXCLUDED.kind,channel=EXCLUDED.channel,people_id=EXCLUDED.people_id,due_at=EXCLUDED.due_at,status=EXCLUDED.status,payload=EXCLUDED.payload,attempts=EXCLUDED.attempts,created_at=EXCLUDED.created_at,updated_at=EXCLUDED.updated_at WHERE littly_outbox.person_id=EXCLUDED.person_id`, o.ID, personID, o.Kind, o.Channel, nullStr(o.PeopleID), o.DueAt, o.Status, o.Payload, o.Attempts, o.CreatedAt); err != nil {
			return err
		}
	}
	oldEvents := map[string]string{}
	for _, row := range previous.Events {
		b, _ := json.Marshal(row)
		oldEvents[row.ID] = string(b)
	}
	tables["littly_events"] = []string{}
	for _, e := range st.Events {
		tables["littly_events"] = append(tables["littly_events"], e.ID)
		if b, err := json.Marshal(e); err != nil {
			return err
		} else if oldEvents[e.ID] == string(b) {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO littly_events (id,person_id,at,kind,title,detail,people_id,activity_id)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT (id) DO UPDATE SET at=EXCLUDED.at,kind=EXCLUDED.kind,title=EXCLUDED.title,detail=EXCLUDED.detail,people_id=EXCLUDED.people_id,activity_id=EXCLUDED.activity_id WHERE littly_events.person_id=EXCLUDED.person_id`, e.ID, personID, e.At, e.Kind, e.Title, e.Detail, nullStr(e.PeopleID), nullStr(e.ActivityID)); err != nil {
			return err
		}
	}
	oldDiaries := map[string]string{}
	for _, row := range previous.Diaries {
		b, _ := json.Marshal(row)
		oldDiaries[row.ID] = string(b)
	}
	tables["littly_diaries"] = []string{}
	for _, d := range st.Diaries {
		tables["littly_diaries"] = append(tables["littly_diaries"], d.ID)
		if b, err := json.Marshal(d); err != nil {
			return err
		} else if oldDiaries[d.ID] == string(b) {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO littly_diaries (id,person_id,day,content,mood,summary,at)
 VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (id) DO UPDATE SET day=EXCLUDED.day,content=EXCLUDED.content,mood=EXCLUDED.mood,summary=EXCLUDED.summary,at=EXCLUDED.at WHERE littly_diaries.person_id=EXCLUDED.person_id`, d.ID, personID, d.Day, d.Content, d.Mood, d.Summary, d.At); err != nil {
			return err
		}
	}
	oldDreams := map[string]string{}
	for _, row := range previous.Dreams {
		b, _ := json.Marshal(row)
		oldDreams[row.ID] = string(b)
	}
	tables["littly_dreams"] = []string{}
	for _, d := range st.Dreams {
		tables["littly_dreams"] = append(tables["littly_dreams"], d.ID)
		if b, err := json.Marshal(d); err != nil {
			return err
		} else if oldDreams[d.ID] == string(b) {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO littly_dreams (id,person_id,started_at,ended_at,status,summary)
 VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (id) DO UPDATE SET started_at=EXCLUDED.started_at,ended_at=EXCLUDED.ended_at,status=EXCLUDED.status,summary=EXCLUDED.summary WHERE littly_dreams.person_id=EXCLUDED.person_id`, d.ID, personID, d.StartedAt, d.EndedAt, d.Status, d.Summary); err != nil {
			return err
		}
	}
	for table, ids := range tables {
		if _, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE person_id=$1 AND NOT (id = ANY($2::text[]))", personID, ids); err != nil {
			return err
		}
	}
	return nil
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// nullableTime maps the zero instant to SQL NULL, so an unset timestamp does not
// become year 1 in the mirror.
func nullableTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}
