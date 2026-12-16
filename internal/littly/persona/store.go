package persona

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type GoalQuery struct {
	InstanceID string
	Status     string
	DueBefore  time.Time
	Limit      int
}

type Store interface {
	Now(ctx context.Context, instanceID string) (NowState, bool, error)
	PutNow(ctx context.Context, state NowState) error
	PutGoal(ctx context.Context, goal Goal) error
	Goal(ctx context.Context, id string) (Goal, bool, error)
	Goals(ctx context.Context, query GoalQuery) ([]Goal, error)
	PutGrowthProposal(ctx context.Context, proposal GrowthProposal) error
	GrowthProposals(ctx context.Context, instanceID string, limit int) ([]GrowthProposal, error)
	GrowthProposal(ctx context.Context, id string) (GrowthProposal, bool, error)
	Self(ctx context.Context, instanceID string) (SelfState, bool, error)
	PutSelf(ctx context.Context, state SelfState) error
	PutSelfIfVersion(ctx context.Context, state SelfState, expectedVersion int64) (bool, error)
	ApplyGrowthRevision(ctx context.Context, state SelfState, expectedVersion int64, proposal GrowthProposal) (bool, error)
	SelfRevisions(ctx context.Context, instanceID string, limit int) ([]SelfState, error)
	IdentitySeed(ctx context.Context, instanceID string) (IdentitySeed, bool, error)
	PutIdentitySeedIfAbsent(ctx context.Context, seed IdentitySeed) (bool, error)
	IdentityProfile(ctx context.Context, instanceID string) (IdentityProfile, bool, error)
	PutIdentityProfile(ctx context.Context, profile IdentityProfile) error
	CardProfile(ctx context.Context, instanceID string) (CardProfile, bool, error)
	PutCardProfile(ctx context.Context, profile CardProfile) error
	PutWorkspaceItem(ctx context.Context, item WorkspaceItem) error
	WorkspaceItems(ctx context.Context, query WorkspaceQuery) ([]WorkspaceItem, error)
}

type SQLiteStore struct {
	db *sql.DB
}

func OpenSQLiteStore(path string) (*SQLiteStore, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	store := &SQLiteStore{db: db}
	if err := store.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *SQLiteStore) ensureColumn(table, name, definition string) error {
	rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var columnName, columnType string
		var notNull int
		var defaultValue any
		var pk int
		if err := rows.Scan(&cid, &columnName, &columnType, &notNull, &defaultValue, &pk); err != nil {
			return err
		}
		if columnName == name {
			return nil
		}
	}
	_, err = s.db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + definition)
	return err
}

func (s *SQLiteStore) Close() error { return s.db.Close() }

func (s *SQLiteStore) migrate() error {
	statements := []string{
		`PRAGMA busy_timeout = 5000`,
		`CREATE TABLE IF NOT EXISTS v3_now_states (
			instance_id TEXT PRIMARY KEY,
			doing TEXT NOT NULL,
			feeling TEXT NOT NULL,
			situation TEXT NOT NULL,
			open_loops TEXT NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS v3_goals (
			id TEXT PRIMARY KEY,
			instance_id TEXT NOT NULL,
			text TEXT NOT NULL,
			kind TEXT NOT NULL,
			status TEXT NOT NULL,
			source_event_id TEXT NOT NULL,
			target_person_id TEXT NOT NULL,
			due_text TEXT NOT NULL,
			due_at INTEGER NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			completed_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_v3_goals_instance_status ON v3_goals(instance_id, status, due_at)`,
		`CREATE TABLE IF NOT EXISTS v3_self_states (
			instance_id TEXT PRIMARY KEY,
			immutable_base TEXT NOT NULL,
			public_addendum TEXT NOT NULL,
			private_self TEXT NOT NULL,
			version INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS v3_self_revisions (
			instance_id TEXT NOT NULL,
			version INTEGER NOT NULL,
			immutable_base TEXT NOT NULL,
			public_addendum TEXT NOT NULL,
			private_self TEXT NOT NULL,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY(instance_id, version)
		)`,
		`CREATE TABLE IF NOT EXISTS v3_identity_seeds (
			instance_id TEXT PRIMARY KEY,
			seed_json TEXT NOT NULL,
			seed_hash TEXT NOT NULL,
			version INTEGER NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS v3_identity_profiles (
			instance_id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			nickname TEXT NOT NULL,
			birth_date TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS v3_card_profiles (
			instance_id TEXT PRIMARY KEY,
			contacts_json TEXT NOT NULL,
			avatar_content_type TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS v3_workspace_items (
			id TEXT PRIMARY KEY,
			instance_id TEXT NOT NULL,
			kind TEXT NOT NULL,
			title TEXT NOT NULL,
			body TEXT NOT NULL,
			source_event_ids TEXT NOT NULL DEFAULT '[]',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_v3_workspace_items_instance_kind ON v3_workspace_items(instance_id, kind, updated_at DESC)`,
		`CREATE TABLE IF NOT EXISTS v3_growth_proposals (
			id TEXT PRIMARY KEY,
			instance_id TEXT NOT NULL,
			summary TEXT NOT NULL,
			public_self_draft TEXT NOT NULL,
			private_notes TEXT NOT NULL,
			evidence_event_ids TEXT NOT NULL,
			status TEXT NOT NULL,
			created_at INTEGER NOT NULL
		)`,
	}
	for _, statement := range statements {
		if _, err := s.db.Exec(statement); err != nil {
			return fmt.Errorf("persona migrate: %w", err)
		}
	}
	if err := s.ensureColumn("v3_goals", "target_person_id", "target_person_id TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("persona migrate goal target column: %w", err)
	}
	for name, ddl := range map[string]string{
		"outcome":      "outcome TEXT NOT NULL DEFAULT 'revision'",
		"scope":        "scope TEXT NOT NULL DEFAULT 'stable_trait'",
		"observation":  "observation TEXT NOT NULL DEFAULT ''",
		"patches":      "patches TEXT NOT NULL DEFAULT '[]'",
		"base_version": "base_version INTEGER NOT NULL DEFAULT 0",
	} {
		if err := s.ensureColumn("v3_growth_proposals", name, ddl); err != nil {
			return fmt.Errorf("persona migrate growth %s column: %w", name, err)
		}
	}
	return nil
}

func (s *SQLiteStore) Now(ctx context.Context, instanceID string) (NowState, bool, error) {
	row := s.db.QueryRowContext(ctx, `SELECT doing, feeling, situation, open_loops, updated_at FROM v3_now_states WHERE instance_id = ?`, instanceID)
	var state NowState
	var situation, openLoops string
	var updatedAt int64
	state.InstanceID = instanceID
	err := row.Scan(&state.Doing, &state.Feeling, &situation, &openLoops, &updatedAt)
	if err == sql.ErrNoRows {
		return NowState{}, false, nil
	}
	if err != nil {
		return NowState{}, false, err
	}
	state.Situation = decodeLines(situation)
	state.OpenLoops = decodeLines(openLoops)
	state.UpdatedAt = nanoTime(updatedAt)
	return state, true, nil
}

func (s *SQLiteStore) PutNow(ctx context.Context, state NowState) error {
	if err := ValidateNowState(state); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO v3_now_states(instance_id, doing, feeling, situation, open_loops, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(instance_id) DO UPDATE SET doing=excluded.doing, feeling=excluded.feeling,
		situation=excluded.situation, open_loops=excluded.open_loops, updated_at=excluded.updated_at`,
		state.InstanceID, state.Doing, state.Feeling, encodeLines(state.Situation), encodeLines(state.OpenLoops), unixNano(state.UpdatedAt))
	return err
}

func (s *SQLiteStore) PutGoal(ctx context.Context, goal Goal) error {
	if goal.Status == "" {
		goal.Status = GoalOpen
	}
	if goal.Kind == "" {
		goal.Kind = "intention"
	}
	if err := ValidateGoal(goal); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO v3_goals(id, instance_id, text, kind, status, source_event_id, target_person_id, due_text, due_at, created_at, updated_at, completed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET text=excluded.text, kind=excluded.kind, status=excluded.status,
		source_event_id=excluded.source_event_id, target_person_id=excluded.target_person_id, due_text=excluded.due_text, due_at=excluded.due_at, updated_at=excluded.updated_at, completed_at=excluded.completed_at`,
		goal.ID, goal.InstanceID, goal.Text, goal.Kind, goal.Status, goal.SourceEventID, goal.TargetPersonID, goal.DueText,
		unixNano(goal.DueAt), unixNano(goal.CreatedAt), unixNano(goal.UpdatedAt), unixNano(goal.CompletedAt))
	return err
}

func (s *SQLiteStore) Goal(ctx context.Context, id string) (Goal, bool, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, instance_id, text, kind, status, source_event_id, target_person_id, due_text, due_at, created_at, updated_at, completed_at FROM v3_goals WHERE id = ?`, id)
	goal, err := scanGoal(row)
	if err == sql.ErrNoRows {
		return Goal{}, false, nil
	}
	return goal, err == nil, err
}

func (s *SQLiteStore) Goals(ctx context.Context, query GoalQuery) ([]Goal, error) {
	if query.InstanceID == "" {
		query.InstanceID = "littly"
	}
	if query.Limit <= 0 {
		query.Limit = 50
	}
	sqlText := `SELECT id, instance_id, text, kind, status, source_event_id, target_person_id, due_text, due_at, created_at, updated_at, completed_at FROM v3_goals WHERE instance_id = ?`
	args := []any{query.InstanceID}
	if query.Status != "" {
		sqlText += ` AND status = ?`
		args = append(args, query.Status)
	}
	if !query.DueBefore.IsZero() {
		sqlText += ` AND due_at > 0 AND due_at <= ?`
		args = append(args, unixNano(query.DueBefore))
	}
	sqlText += ` ORDER BY CASE WHEN due_at = 0 THEN 1 ELSE 0 END, due_at ASC, created_at ASC LIMIT ?`
	args = append(args, query.Limit)
	rows, err := s.db.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Goal{}
	for rows.Next() {
		goal, err := scanGoal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, goal)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) GrowthProposal(ctx context.Context, id string) (GrowthProposal, bool, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, instance_id, outcome, scope, summary, observation, patches, base_version, public_self_draft, private_notes, evidence_event_ids, status, created_at
		FROM v3_growth_proposals WHERE id = ?`, id)
	var proposal GrowthProposal
	var evidence, patches string
	var createdAt int64
	err := row.Scan(&proposal.ID, &proposal.InstanceID, &proposal.Outcome, &proposal.Scope, &proposal.Summary, &proposal.Observation,
		&patches, &proposal.BaseVersion, &proposal.PublicSelfDraft, &proposal.PrivateNotes, &evidence, &proposal.Status, &createdAt)
	if err == sql.ErrNoRows {
		return GrowthProposal{}, false, nil
	}
	if err != nil {
		return GrowthProposal{}, false, err
	}
	_ = json.Unmarshal([]byte(evidence), &proposal.EvidenceEventIDs)
	_ = json.Unmarshal([]byte(patches), &proposal.Patches)
	proposal.CreatedAt = nanoTime(createdAt)
	return proposal, true, nil
}

func (s *SQLiteStore) Self(ctx context.Context, instanceID string) (SelfState, bool, error) {
	row := s.db.QueryRowContext(ctx, `SELECT immutable_base, public_addendum, private_self, version, updated_at FROM v3_self_states WHERE instance_id = ?`, instanceID)
	state := SelfState{InstanceID: instanceID}
	var updatedAt int64
	err := row.Scan(&state.ImmutableBase, &state.PublicAddendum, &state.PrivateSelf, &state.Version, &updatedAt)
	if err == sql.ErrNoRows {
		return SelfState{}, false, nil
	}
	if err != nil {
		return SelfState{}, false, err
	}
	state.UpdatedAt = nanoTime(updatedAt)
	return state, true, nil
}

func (s *SQLiteStore) PutSelf(ctx context.Context, state SelfState) error {
	if err := ValidateSelfState(state); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO v3_self_states(instance_id, immutable_base, public_addendum, private_self, version, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(instance_id) DO UPDATE SET immutable_base=excluded.immutable_base,
		public_addendum=excluded.public_addendum, private_self=excluded.private_self,
		version=excluded.version, updated_at=excluded.updated_at`,
		state.InstanceID, state.ImmutableBase, state.PublicAddendum, state.PrivateSelf, state.Version, unixNano(state.UpdatedAt))
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO v3_self_revisions(instance_id, version, immutable_base, public_addendum, private_self, updated_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(instance_id, version) DO NOTHING`,
		state.InstanceID, state.Version, state.ImmutableBase, state.PublicAddendum, state.PrivateSelf, unixNano(state.UpdatedAt))
	return err
}

func (s *SQLiteStore) PutSelfIfVersion(ctx context.Context, state SelfState, expectedVersion int64) (bool, error) {
	if err := ValidateSelfState(state); err != nil {
		return false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `UPDATE v3_self_states SET immutable_base=?, public_addendum=?, private_self=?, version=?, updated_at=?
		WHERE instance_id=? AND version=?`, state.ImmutableBase, state.PublicAddendum, state.PrivateSelf, state.Version, unixNano(state.UpdatedAt), state.InstanceID, expectedVersion)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if affected == 0 {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO v3_self_revisions(instance_id, version, immutable_base, public_addendum, private_self, updated_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(instance_id, version) DO NOTHING`,
		state.InstanceID, state.Version, state.ImmutableBase, state.PublicAddendum, state.PrivateSelf, unixNano(state.UpdatedAt)); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (s *SQLiteStore) ApplyGrowthRevision(ctx context.Context, state SelfState, expectedVersion int64, proposal GrowthProposal) (bool, error) {
	if err := ValidateSelfState(state); err != nil {
		return false, err
	}
	if err := ValidateGrowthProposal(proposal); err != nil {
		return false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `UPDATE v3_self_states SET immutable_base=?, public_addendum=?, private_self=?, version=?, updated_at=?
		WHERE instance_id=? AND version=?`, state.ImmutableBase, state.PublicAddendum, state.PrivateSelf, state.Version, unixNano(state.UpdatedAt), state.InstanceID, expectedVersion)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil || affected == 0 {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO v3_self_revisions(instance_id, version, immutable_base, public_addendum, private_self, updated_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(instance_id, version) DO NOTHING`,
		state.InstanceID, state.Version, state.ImmutableBase, state.PublicAddendum, state.PrivateSelf, unixNano(state.UpdatedAt)); err != nil {
		return false, err
	}
	result, err = tx.ExecContext(ctx, `UPDATE v3_growth_proposals SET status=?, public_self_draft=? WHERE id=? AND status=?`,
		GrowthApplied, state.PublicAddendum, proposal.ID, GrowthShadow)
	if err != nil {
		return false, err
	}
	affected, err = result.RowsAffected()
	if err != nil || affected == 0 {
		return false, err
	}
	return true, tx.Commit()
}

func (s *SQLiteStore) SelfRevisions(ctx context.Context, instanceID string, limit int) ([]SelfState, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `SELECT immutable_base, public_addendum, private_self, version, updated_at
		FROM v3_self_revisions WHERE instance_id = ? ORDER BY version DESC LIMIT ?`, instanceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SelfState{}
	for rows.Next() {
		state := SelfState{InstanceID: instanceID}
		var updatedAt int64
		if err := rows.Scan(&state.ImmutableBase, &state.PublicAddendum, &state.PrivateSelf, &state.Version, &updatedAt); err != nil {
			return nil, err
		}
		state.UpdatedAt = nanoTime(updatedAt)
		out = append(out, state)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) PutGrowthProposal(ctx context.Context, proposal GrowthProposal) error {
	if err := ValidateGrowthProposal(proposal); err != nil {
		return err
	}
	raw, _ := json.Marshal(proposal.EvidenceEventIDs)
	patches, _ := json.Marshal(proposal.Patches)
	_, err := s.db.ExecContext(ctx, `INSERT INTO v3_growth_proposals(id, instance_id, outcome, scope, summary, observation, patches, base_version, public_self_draft, private_notes, evidence_event_ids, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET outcome=excluded.outcome, scope=excluded.scope, summary=excluded.summary,
		observation=excluded.observation, patches=excluded.patches, base_version=excluded.base_version,
		public_self_draft=excluded.public_self_draft, private_notes=excluded.private_notes,
		evidence_event_ids=excluded.evidence_event_ids, status=excluded.status`,
		proposal.ID, proposal.InstanceID, proposal.Outcome, proposal.Scope, proposal.Summary, proposal.Observation, string(patches), proposal.BaseVersion, proposal.PublicSelfDraft, proposal.PrivateNotes, string(raw), proposal.Status, unixNano(proposal.CreatedAt))
	return err
}

func (s *SQLiteStore) GrowthProposals(ctx context.Context, instanceID string, limit int) ([]GrowthProposal, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, instance_id, outcome, scope, summary, observation, patches, base_version, public_self_draft, private_notes, evidence_event_ids, status, created_at
		FROM v3_growth_proposals WHERE instance_id = ? ORDER BY created_at DESC LIMIT ?`, instanceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GrowthProposal{}
	for rows.Next() {
		var proposal GrowthProposal
		var evidence, patches string
		var createdAt int64
		if err := rows.Scan(&proposal.ID, &proposal.InstanceID, &proposal.Outcome, &proposal.Scope, &proposal.Summary, &proposal.Observation,
			&patches, &proposal.BaseVersion, &proposal.PublicSelfDraft, &proposal.PrivateNotes, &evidence, &proposal.Status, &createdAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(evidence), &proposal.EvidenceEventIDs)
		_ = json.Unmarshal([]byte(patches), &proposal.Patches)
		proposal.CreatedAt = nanoTime(createdAt)
		out = append(out, proposal)
	}
	return out, rows.Err()
}

type scanner interface{ Scan(dest ...any) error }

func (s *SQLiteStore) IdentitySeed(ctx context.Context, instanceID string) (IdentitySeed, bool, error) {
	row := s.db.QueryRowContext(ctx, `SELECT seed_json, created_at, updated_at FROM v3_identity_seeds WHERE instance_id = ?`, instanceID)
	var raw string
	var created, updated int64
	if err := row.Scan(&raw, &created, &updated); err == sql.ErrNoRows {
		return IdentitySeed{}, false, nil
	} else if err != nil {
		return IdentitySeed{}, false, err
	}
	var seed IdentitySeed
	if err := json.Unmarshal([]byte(raw), &seed); err != nil {
		return IdentitySeed{}, false, fmt.Errorf("decode identity seed: %w", err)
	}
	seed.InstanceID = instanceID
	seed.CreatedAt = nanoTime(created)
	seed.UpdatedAt = nanoTime(updated)
	return NormalizeIdentitySeed(seed), true, nil
}

// PutIdentitySeedIfAbsent is intentionally insert-only. First-run identity is
// not a mutable persona editing surface and must never silently overwrite SELF
// or an already confirmed seed.
func (s *SQLiteStore) PutIdentitySeedIfAbsent(ctx context.Context, seed IdentitySeed) (bool, error) {
	seed = NormalizeIdentitySeed(seed)
	if err := ValidateIdentitySeed(seed, true); err != nil {
		return false, err
	}
	raw, err := json.Marshal(seed)
	if err != nil {
		return false, err
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO v3_identity_seeds(instance_id, seed_json, seed_hash, version, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(instance_id) DO NOTHING`,
		seed.InstanceID, string(raw), IdentitySeedFingerprint(seed), seed.Version, unixNano(seed.CreatedAt), unixNano(seed.UpdatedAt))
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected == 1, err
}

func (s *SQLiteStore) IdentityProfile(ctx context.Context, instanceID string) (IdentityProfile, bool, error) {
	row := s.db.QueryRowContext(ctx, `SELECT name, nickname, birth_date, created_at, updated_at FROM v3_identity_profiles WHERE instance_id = ?`, instanceID)
	var profile IdentityProfile
	var created, updated int64
	if err := row.Scan(&profile.Name, &profile.Nickname, &profile.BirthDate, &created, &updated); err == sql.ErrNoRows {
		return IdentityProfile{}, false, nil
	} else if err != nil {
		return IdentityProfile{}, false, err
	}
	profile.InstanceID = instanceID
	profile.CreatedAt = nanoTime(created)
	profile.UpdatedAt = nanoTime(updated)
	return profile, true, nil
}

func (s *SQLiteStore) PutIdentityProfile(ctx context.Context, profile IdentityProfile) error {
	if err := ValidateIdentityProfile(profile); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO v3_identity_profiles(instance_id, name, nickname, birth_date, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(instance_id) DO UPDATE SET name=excluded.name, nickname=excluded.nickname,
		birth_date=excluded.birth_date, updated_at=excluded.updated_at`,
		profile.InstanceID, profile.Name, profile.Nickname, profile.BirthDate, unixNano(profile.CreatedAt), unixNano(profile.UpdatedAt))
	return err
}

func (s *SQLiteStore) CardProfile(ctx context.Context, instanceID string) (CardProfile, bool, error) {
	row := s.db.QueryRowContext(ctx, `SELECT contacts_json, avatar_content_type, created_at, updated_at FROM v3_card_profiles WHERE instance_id = ?`, instanceID)
	var raw, avatarType string
	var created, updated int64
	if err := row.Scan(&raw, &avatarType, &created, &updated); err == sql.ErrNoRows {
		return CardProfile{}, false, nil
	} else if err != nil {
		return CardProfile{}, false, err
	}
	var contacts []CardContactMethod
	if err := json.Unmarshal([]byte(raw), &contacts); err != nil {
		return CardProfile{}, false, fmt.Errorf("decode card contacts: %w", err)
	}
	profile := CardProfile{InstanceID: instanceID, AvatarContentType: avatarType, Contacts: contacts, CreatedAt: nanoTime(created), UpdatedAt: nanoTime(updated)}
	return profile, true, nil
}

func (s *SQLiteStore) PutCardProfile(ctx context.Context, profile CardProfile) error {
	if err := ValidateCardProfile(profile); err != nil {
		return err
	}
	raw, err := json.Marshal(profile.Contacts)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO v3_card_profiles(instance_id, contacts_json, avatar_content_type, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(instance_id) DO UPDATE SET contacts_json=excluded.contacts_json,
		avatar_content_type=excluded.avatar_content_type, updated_at=excluded.updated_at`,
		profile.InstanceID, string(raw), profile.AvatarContentType, unixNano(profile.CreatedAt), unixNano(profile.UpdatedAt))
	return err
}

func (s *SQLiteStore) PutWorkspaceItem(ctx context.Context, item WorkspaceItem) error {
	if err := ValidateWorkspaceItem(item); err != nil {
		return err
	}
	raw, _ := json.Marshal(item.SourceEventIDs)
	_, err := s.db.ExecContext(ctx, `INSERT INTO v3_workspace_items(id, instance_id, kind, title, body, source_event_ids, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET kind=excluded.kind, title=excluded.title, body=excluded.body,
		source_event_ids=excluded.source_event_ids, updated_at=excluded.updated_at`,
		item.ID, item.InstanceID, item.Kind, item.Title, item.Body, string(raw), unixNano(item.CreatedAt), unixNano(item.UpdatedAt))
	return err
}

func (s *SQLiteStore) WorkspaceItems(ctx context.Context, query WorkspaceQuery) ([]WorkspaceItem, error) {
	if query.InstanceID == "" {
		query.InstanceID = "littly"
	}
	if query.Limit <= 0 {
		query.Limit = 20
	}
	sqlText := `SELECT id, instance_id, kind, title, body, source_event_ids, created_at, updated_at FROM v3_workspace_items WHERE instance_id = ?`
	args := []any{query.InstanceID}
	if query.Kind != "" {
		sqlText += ` AND kind = ?`
		args = append(args, query.Kind)
	}
	sqlText += ` ORDER BY updated_at DESC LIMIT ?`
	args = append(args, query.Limit)
	rows, err := s.db.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkspaceItem{}
	needle := strings.ToLower(strings.TrimSpace(query.Text))
	for rows.Next() {
		item, err := scanWorkspaceItem(rows)
		if err != nil {
			return nil, err
		}
		if needle != "" && !strings.Contains(strings.ToLower(item.Title+"\n"+item.Body), needle) {
			continue
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func scanWorkspaceItem(rows interface{ Scan(...any) error }) (WorkspaceItem, error) {
	var item WorkspaceItem
	var raw string
	var created, updated int64
	err := rows.Scan(&item.ID, &item.InstanceID, &item.Kind, &item.Title, &item.Body, &raw, &created, &updated)
	if err != nil {
		return WorkspaceItem{}, err
	}
	_ = json.Unmarshal([]byte(raw), &item.SourceEventIDs)
	item.CreatedAt = nanoTime(created)
	item.UpdatedAt = nanoTime(updated)
	return item, nil
}

func scanGoal(row scanner) (Goal, error) {
	var goal Goal
	var dueAt, createdAt, updatedAt, completedAt int64
	err := row.Scan(&goal.ID, &goal.InstanceID, &goal.Text, &goal.Kind, &goal.Status, &goal.SourceEventID, &goal.TargetPersonID, &goal.DueText,
		&dueAt, &createdAt, &updatedAt, &completedAt)
	goal.DueAt = nanoTime(dueAt)
	goal.CreatedAt = nanoTime(createdAt)
	goal.UpdatedAt = nanoTime(updatedAt)
	goal.CompletedAt = nanoTime(completedAt)
	return goal, err
}

func encodeLines(lines []string) string {
	raw, _ := json.Marshal(cleanLines(lines))
	return string(raw)
}

func decodeLines(raw string) []string {
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return cleanLines(out)
}

func unixNano(value time.Time) int64 {
	if value.IsZero() {
		return 0
	}
	return value.UTC().UnixNano()
}

func nanoTime(value int64) time.Time {
	if value == 0 {
		return time.Time{}
	}
	return time.Unix(0, value).UTC()
}
