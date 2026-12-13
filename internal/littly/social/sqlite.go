package social

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

type Store interface {
	PutPerson(ctx context.Context, person Person) error
	Person(ctx context.Context, instanceID, id string) (Person, bool, error)
	People(ctx context.Context, instanceID string, limit int) ([]Person, error)
	BindAccount(ctx context.Context, account ChannelAccount) error
	AccountByExternal(ctx context.Context, instanceID, channel, externalID string) (ChannelAccount, bool, error)
	AccountsForPerson(ctx context.Context, instanceID, personID string) ([]ChannelAccount, error)
	PutPresence(ctx context.Context, presence Presence) error
	PresenceForConversation(ctx context.Context, instanceID, channel, conversationID string) ([]Presence, error)
	PutRelationshipAssessment(ctx context.Context, assessment RelationshipAssessment) error
	RelationshipAssessments(ctx context.Context, instanceID, personID string, limit int) ([]RelationshipAssessment, error)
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

func (s *SQLiteStore) Close() error { return s.db.Close() }

func (s *SQLiteStore) migrate() error {
	statements := []string{
		`PRAGMA busy_timeout = 5000`,
		`CREATE TABLE IF NOT EXISTS v3_people (
			id TEXT NOT NULL,
			instance_id TEXT NOT NULL,
			display_name TEXT NOT NULL,
			nickname TEXT NOT NULL,
			timezone TEXT NOT NULL,
			tier TEXT NOT NULL,
			relationship TEXT NOT NULL,
			boundaries TEXT NOT NULL,
			important INTEGER NOT NULL,
			brief TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY(instance_id, id)
		)`,
		`CREATE TABLE IF NOT EXISTS v3_channel_accounts (
			id TEXT PRIMARY KEY,
			instance_id TEXT NOT NULL,
			person_id TEXT NOT NULL,
			channel TEXT NOT NULL,
			external_id TEXT NOT NULL,
			conversation_id TEXT NOT NULL,
			verified INTEGER NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			UNIQUE(instance_id, channel, external_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_v3_channel_accounts_person ON v3_channel_accounts(instance_id, person_id)`,
		`CREATE TABLE IF NOT EXISTS v3_presence (
			instance_id TEXT NOT NULL,
			person_id TEXT NOT NULL,
			channel TEXT NOT NULL,
			conversation_id TEXT NOT NULL,
			state TEXT NOT NULL,
			last_active_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY(instance_id, person_id, channel, conversation_id)
		)`,
		`CREATE TABLE IF NOT EXISTS v3_relationship_assessments (
			id TEXT PRIMARY KEY,
			instance_id TEXT NOT NULL,
			person_id TEXT NOT NULL,
			tier TEXT NOT NULL,
			relationship TEXT NOT NULL,
			boundaries TEXT NOT NULL,
			brief TEXT NOT NULL,
			summary TEXT NOT NULL,
			source_event_ids TEXT NOT NULL,
			certainty TEXT NOT NULL,
			needs_confirmation INTEGER NOT NULL,
			confirmation_question TEXT NOT NULL,
			supersedes_id TEXT NOT NULL,
			created_by TEXT NOT NULL,
			created_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_v3_relationship_assessments_person ON v3_relationship_assessments(instance_id, person_id, created_at)`,
	}
	for _, statement := range statements {
		if _, err := s.db.Exec(statement); err != nil {
			return fmt.Errorf("social migrate: %w", err)
		}
	}
	if err := s.ensureColumn("v3_people", "boundaries", "boundaries TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("social migrate people column: %w", err)
	}
	if err := s.ensureColumn("v3_relationship_assessments", "boundaries", "boundaries TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("social migrate relationship column: %w", err)
	}
	for _, column := range []struct{ name, definition string }{
		{"certainty", "certainty TEXT NOT NULL DEFAULT 'speculative'"},
		{"needs_confirmation", "needs_confirmation INTEGER NOT NULL DEFAULT 0"},
		{"confirmation_question", "confirmation_question TEXT NOT NULL DEFAULT ''"},
		{"supersedes_id", "supersedes_id TEXT NOT NULL DEFAULT ''"},
	} {
		if err := s.ensureColumn("v3_relationship_assessments", column.name, column.definition); err != nil {
			return fmt.Errorf("social migrate relationship column: %w", err)
		}
	}
	return nil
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
			return rows.Err()
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = s.db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + definition)
	return err
}

func (s *SQLiteStore) PutPerson(ctx context.Context, person Person) error {
	if err := ValidatePerson(person); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO v3_people(id,instance_id,display_name,nickname,timezone,tier,relationship,boundaries,important,brief,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(instance_id,id) DO UPDATE SET display_name=excluded.display_name,nickname=excluded.nickname,
		timezone=excluded.timezone,tier=excluded.tier,relationship=excluded.relationship,boundaries=excluded.boundaries,important=excluded.important,
		brief=excluded.brief,updated_at=excluded.updated_at`,
		person.ID, person.InstanceID, person.DisplayName, person.Nickname, person.Timezone, tierOrDefault(person.Tier), person.Relationship,
		person.Boundaries, boolInt(person.Important), person.Brief, unixNano(person.CreatedAt), unixNano(person.UpdatedAt))
	return err
}

func (s *SQLiteStore) Person(ctx context.Context, instanceID, id string) (Person, bool, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,instance_id,display_name,nickname,timezone,tier,relationship,boundaries,important,brief,created_at,updated_at
		FROM v3_people WHERE instance_id=? AND id=?`, instanceID, id)
	person, err := scanPerson(row)
	if err == sql.ErrNoRows {
		return Person{}, false, nil
	}
	return person, err == nil, err
}

func (s *SQLiteStore) People(ctx context.Context, instanceID string, limit int) ([]Person, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,instance_id,display_name,nickname,timezone,tier,relationship,boundaries,important,brief,created_at,updated_at
		FROM v3_people WHERE instance_id=? ORDER BY updated_at DESC LIMIT ?`, instanceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Person{}
	for rows.Next() {
		person, err := scanPerson(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, person)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) BindAccount(ctx context.Context, account ChannelAccount) error {
	if err := ValidateChannelAccount(account); err != nil {
		return err
	}
	if _, found, err := s.Person(ctx, account.InstanceID, account.PersonID); err != nil {
		return err
	} else if !found {
		return fmt.Errorf("channel account %q person %q does not exist", account.ID, account.PersonID)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO v3_channel_accounts(id,instance_id,person_id,channel,external_id,conversation_id,verified,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT(instance_id,channel,external_id) DO UPDATE SET person_id=excluded.person_id,
		conversation_id=excluded.conversation_id,verified=excluded.verified,updated_at=excluded.updated_at`,
		account.ID, account.InstanceID, account.PersonID, account.Channel, account.ExternalID, account.ConversationID,
		boolInt(account.Verified), unixNano(account.CreatedAt), unixNano(account.UpdatedAt))
	return err
}

func (s *SQLiteStore) AccountByExternal(ctx context.Context, instanceID, channel, externalID string) (ChannelAccount, bool, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,instance_id,person_id,channel,external_id,conversation_id,verified,created_at,updated_at
		FROM v3_channel_accounts WHERE instance_id=? AND channel=? AND external_id=?`, instanceID, channel, externalID)
	account, err := scanAccount(row)
	if err == sql.ErrNoRows {
		return ChannelAccount{}, false, nil
	}
	return account, err == nil, err
}

func (s *SQLiteStore) AccountsForPerson(ctx context.Context, instanceID, personID string) ([]ChannelAccount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,instance_id,person_id,channel,external_id,conversation_id,verified,created_at,updated_at
		FROM v3_channel_accounts WHERE instance_id=? AND person_id=? ORDER BY channel, external_id`, instanceID, personID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChannelAccount{}
	for rows.Next() {
		account, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, account)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) PutPresence(ctx context.Context, presence Presence) error {
	if err := ValidatePresence(presence); err != nil {
		return err
	}
	if _, found, err := s.Person(ctx, presence.InstanceID, presence.PersonID); err != nil {
		return err
	} else if !found {
		return fmt.Errorf("presence person %q does not exist", presence.PersonID)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO v3_presence(instance_id,person_id,channel,conversation_id,state,last_active_at,updated_at)
		VALUES (?,?,?,?,?,?,?)
		ON CONFLICT(instance_id,person_id,channel,conversation_id) DO UPDATE SET state=excluded.state,
		last_active_at=excluded.last_active_at,updated_at=excluded.updated_at
		WHERE v3_presence.last_active_at <= excluded.last_active_at`,
		presence.InstanceID, presence.PersonID, presence.Channel, presence.ConversationID, presence.State,
		unixNano(presence.LastActiveAt), unixNano(presence.UpdatedAt))
	return err
}

func (s *SQLiteStore) PresenceForConversation(ctx context.Context, instanceID, channel, conversationID string) ([]Presence, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT instance_id,person_id,channel,conversation_id,state,last_active_at,updated_at
		FROM v3_presence WHERE instance_id=? AND channel=? AND conversation_id=? ORDER BY updated_at DESC`, instanceID, channel, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Presence{}
	for rows.Next() {
		var presence Presence
		var last, updated int64
		if err := rows.Scan(&presence.InstanceID, &presence.PersonID, &presence.Channel, &presence.ConversationID, &presence.State, &last, &updated); err != nil {
			return nil, err
		}
		presence.LastActiveAt = nanoTime(last)
		presence.UpdatedAt = nanoTime(updated)
		out = append(out, presence)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) PutRelationshipAssessment(ctx context.Context, assessment RelationshipAssessment) error {
	if err := ValidateRelationshipAssessment(assessment); err != nil {
		return err
	}
	refs, err := json.Marshal(assessment.SourceEventIDs)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO v3_relationship_assessments(id,instance_id,person_id,tier,relationship,boundaries,brief,summary,source_event_ids,certainty,needs_confirmation,confirmation_question,supersedes_id,created_by,created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO NOTHING`,
		assessment.ID, assessment.InstanceID, assessment.PersonID, assessment.Tier, assessment.Relationship, assessment.Boundaries, assessment.Brief,
		assessment.Summary, string(refs), assessment.Certainty, boolInt(assessment.NeedsConfirmation), assessment.ConfirmationQuestion, assessment.SupersedesID, assessment.CreatedBy, unixNano(assessment.CreatedAt))
	return err
}

func (s *SQLiteStore) RelationshipAssessments(ctx context.Context, instanceID, personID string, limit int) ([]RelationshipAssessment, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,instance_id,person_id,tier,relationship,boundaries,brief,summary,source_event_ids,certainty,needs_confirmation,confirmation_question,supersedes_id,created_by,created_at
		FROM v3_relationship_assessments WHERE instance_id=? AND person_id=? ORDER BY created_at DESC LIMIT ?`, instanceID, personID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RelationshipAssessment{}
	for rows.Next() {
		var assessment RelationshipAssessment
		var refs string
		var needsConfirmation int
		var created int64
		if err := rows.Scan(&assessment.ID, &assessment.InstanceID, &assessment.PersonID, &assessment.Tier, &assessment.Relationship,
			&assessment.Boundaries, &assessment.Brief, &assessment.Summary, &refs, &assessment.Certainty, &needsConfirmation, &assessment.ConfirmationQuestion, &assessment.SupersedesID, &assessment.CreatedBy, &created); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(refs), &assessment.SourceEventIDs)
		assessment.NeedsConfirmation = needsConfirmation != 0
		assessment.CreatedAt = nanoTime(created)
		out = append(out, assessment)
	}
	return out, rows.Err()
}

type socialScanner interface{ Scan(dest ...any) error }

func scanPerson(row socialScanner) (Person, error) {
	var person Person
	var important int
	var created, updated int64
	err := row.Scan(&person.ID, &person.InstanceID, &person.DisplayName, &person.Nickname, &person.Timezone,
		&person.Tier, &person.Relationship, &person.Boundaries, &important, &person.Brief, &created, &updated)
	person.Important = important != 0
	person.CreatedAt = nanoTime(created)
	person.UpdatedAt = nanoTime(updated)
	return person, err
}

func scanAccount(row socialScanner) (ChannelAccount, error) {
	var account ChannelAccount
	var verified int
	var created, updated int64
	err := row.Scan(&account.ID, &account.InstanceID, &account.PersonID, &account.Channel, &account.ExternalID,
		&account.ConversationID, &verified, &created, &updated)
	account.Verified = verified != 0
	account.CreatedAt = nanoTime(created)
	account.UpdatedAt = nanoTime(updated)
	return account, err
}

func tierOrDefault(tier string) string {
	if tier == "" {
		return TierStranger
	}
	return tier
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func unixNano(t time.Time) int64 { return t.UTC().UnixNano() }
func nanoTime(value int64) time.Time {
	return time.Unix(0, value).UTC()
}
