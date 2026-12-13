package memory

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	_ "modernc.org/sqlite"
)

// SQLiteProjectionStore persists rebuildable memory/knowledge projections.
// These tables are derived state and may be rebuilt from SourceEvents; their
// mutability is not a violation of append-only truth.
type SQLiteProjectionStore struct {
	db *sql.DB
}

func OpenSQLiteProjectionStore(path string) (*SQLiteProjectionStore, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	store := &SQLiteProjectionStore{db: db}
	if err := store.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *SQLiteProjectionStore) Close() error { return s.db.Close() }

func (s *SQLiteProjectionStore) migrate() error {
	statements := []string{
		`PRAGMA foreign_keys = ON`,
		`PRAGMA busy_timeout = 5000`,
		`CREATE TABLE IF NOT EXISTS v3_memory_projections (
			id TEXT PRIMARY KEY,
			instance_id TEXT NOT NULL,
			text TEXT NOT NULL,
			kind TEXT NOT NULL,
			audience_scope TEXT NOT NULL,
			audience_people_ids TEXT NOT NULL,
			audience_conversation_id TEXT NOT NULL,
			source_event_ids TEXT NOT NULL,
			source_hash TEXT NOT NULL,
			confidence REAL NOT NULL,
			uncertain INTEGER NOT NULL,
			lifecycle TEXT NOT NULL,
			pinned INTEGER NOT NULL,
			recall_count INTEGER NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			last_recalled_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_v3_memory_projections_instance ON v3_memory_projections(instance_id, lifecycle, updated_at)`,
		`CREATE TABLE IF NOT EXISTS v3_knowledge_projections (
			id TEXT PRIMARY KEY,
			instance_id TEXT NOT NULL,
			title TEXT NOT NULL,
			text TEXT NOT NULL,
			origin TEXT NOT NULL,
			document_id TEXT NOT NULL,
			span TEXT NOT NULL,
			audience_scope TEXT NOT NULL,
			audience_people_ids TEXT NOT NULL,
			audience_conversation_id TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_v3_knowledge_projections_instance ON v3_knowledge_projections(instance_id, updated_at)`,
	}
	for _, statement := range statements {
		if _, err := s.db.Exec(statement); err != nil {
			return fmt.Errorf("memory projection migrate: %w", err)
		}
	}
	return nil
}

func (s *SQLiteProjectionStore) ResetProjections(ctx context.Context, instanceID string) error {
	if strings.TrimSpace(instanceID) == "" {
		return fmt.Errorf("projection reset instance id is required")
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM v3_memory_projections WHERE instance_id = ?`, instanceID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM v3_knowledge_projections WHERE instance_id = ?`, instanceID)
	return err
}

func (s *SQLiteProjectionStore) PutMemory(ctx context.Context, record MemoryRecord) error {
	if record.Lifecycle == "" {
		record.Lifecycle = MemoryActive
	}
	if record.Kind == "" {
		record.Kind = "semantic"
	}
	if err := ValidateMemoryRecord(record); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO v3_memory_projections (
		id, instance_id, text, kind, audience_scope, audience_people_ids, audience_conversation_id, source_event_ids,
		source_hash, confidence, uncertain, lifecycle, pinned, recall_count, created_at, updated_at, last_recalled_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET
		text=excluded.text, kind=excluded.kind, audience_scope=excluded.audience_scope,
		audience_people_ids=excluded.audience_people_ids, audience_conversation_id=excluded.audience_conversation_id, source_event_ids=excluded.source_event_ids,
		source_hash=excluded.source_hash, confidence=excluded.confidence, uncertain=excluded.uncertain,
		lifecycle=excluded.lifecycle, pinned=excluded.pinned, recall_count=excluded.recall_count,
		updated_at=excluded.updated_at, last_recalled_at=excluded.last_recalled_at`,
		record.ID, record.InstanceID, record.Text, record.Kind, record.AudienceScope,
		marshalStrings(record.AudiencePeopleIDs), record.AudienceConversationID, marshalStrings(record.SourceEventIDs), record.SourceHash,
		record.Confidence, boolInt(record.Uncertain), record.Lifecycle, boolInt(record.Pinned), record.RecallCount,
		timeToNano(record.CreatedAt), timeToNano(record.UpdatedAt), timeToNano(record.LastRecalledAt),
	)
	return err
}

func (s *SQLiteProjectionStore) Memory(ctx context.Context, id string) (MemoryRecord, bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, instance_id, text, kind, audience_scope, audience_people_ids, audience_conversation_id,
		source_event_ids, source_hash, confidence, uncertain, lifecycle, pinned, recall_count, created_at, updated_at, last_recalled_at
		FROM v3_memory_projections WHERE id = ?`, id)
	if err != nil {
		return MemoryRecord{}, false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return MemoryRecord{}, false, rows.Err()
	}
	record, err := scanMemory(rows)
	return record, true, err
}

func (s *SQLiteProjectionStore) QueryMemories(ctx context.Context, query MemoryQuery) ([]MemoryRecord, error) {
	if query.InstanceID == "" {
		query.InstanceID = "littly"
	}
	if query.Limit <= 0 {
		query.Limit = 8
	}
	if query.ScanLimit <= 0 {
		query.ScanLimit = 500
	}
	if query.MinScore <= 0 {
		query.MinScore = 0.2
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, instance_id, text, kind, audience_scope, audience_people_ids, audience_conversation_id,
		source_event_ids, source_hash, confidence, uncertain, lifecycle, pinned, recall_count, created_at, updated_at, last_recalled_at
		FROM v3_memory_projections
		WHERE instance_id = ? AND lifecycle = ?
		ORDER BY updated_at DESC LIMIT ?`, query.InstanceID, MemoryActive, query.ScanLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MemoryRecord{}
	terms := lexicalTerms(query.Text)
	for rows.Next() {
		record, err := scanMemory(rows)
		if err != nil {
			return nil, err
		}
		if !memoryVisible(record, query.Viewer) {
			continue
		}
		score := lexicalScore(terms, record.Text)
		if len(terms) > 0 && score < query.MinScore {
			continue
		}
		record.RecallScore = recallRankScore(score, record)
		out = append(out, record)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].RecallScore != out[j].RecallScore {
			return out[i].RecallScore > out[j].RecallScore
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	if len(out) > query.Limit {
		out = out[:query.Limit]
	}
	return out, nil
}

func recallRankScore(lexical float64, record MemoryRecord) float64 {
	score := lexical
	if record.Pinned {
		score += 0.2
	}
	if record.RecallCount > 10 {
		score += 0.2
	} else {
		score += float64(record.RecallCount) * 0.02
	}
	score += record.Confidence * 0.1
	return score
}

func (s *SQLiteProjectionStore) MemoriesCiting(ctx context.Context, eventID string) ([]MemoryRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, instance_id, text, kind, audience_scope, audience_people_ids, audience_conversation_id,
		source_event_ids, source_hash, confidence, uncertain, lifecycle, pinned, recall_count, created_at, updated_at, last_recalled_at
		FROM v3_memory_projections WHERE source_event_ids LIKE ?`, "%"+eventID+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MemoryRecord{}
	for rows.Next() {
		record, err := scanMemory(rows)
		if err != nil {
			return nil, err
		}
		for _, id := range record.SourceEventIDs {
			if id == eventID {
				out = append(out, record)
				break
			}
		}
	}
	return out, rows.Err()
}

func (s *SQLiteProjectionStore) MarkStaleCiting(ctx context.Context, eventID string, at time.Time) (int, error) {
	records, err := s.MemoriesCiting(ctx, eventID)
	if err != nil {
		return 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, record := range records {
		if record.Lifecycle != MemoryActive {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE v3_memory_projections SET lifecycle = ?, updated_at = ? WHERE id = ?`, MemoryStale, timeToNano(at), record.ID); err != nil {
			_ = tx.Rollback()
			return count, err
		}
		count++
	}
	return count, tx.Commit()
}

func (s *SQLiteProjectionStore) TouchMemories(ctx context.Context, ids []string, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE v3_memory_projections SET recall_count = recall_count + 1, last_recalled_at = ? WHERE id = ?`, timeToNano(at), id); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (s *SQLiteProjectionStore) PutKnowledge(ctx context.Context, record KnowledgeRecord) error {
	if record.AudienceScope == "" {
		record.AudienceScope = store.AudienceAgentPublic
	}
	if err := ValidateKnowledgeRecord(record); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO v3_knowledge_projections (
		id, instance_id, title, text, origin, document_id, span, audience_scope, audience_people_ids, audience_conversation_id, created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET
		title=excluded.title, text=excluded.text, origin=excluded.origin, document_id=excluded.document_id,
		span=excluded.span, audience_scope=excluded.audience_scope, audience_people_ids=excluded.audience_people_ids, audience_conversation_id=excluded.audience_conversation_id,
		updated_at=excluded.updated_at`,
		record.ID, record.InstanceID, record.Title, record.Text, record.Origin, record.DocumentID, record.Span,
		record.AudienceScope, marshalStrings(record.AudiencePeopleIDs), record.AudienceConversationID, timeToNano(record.CreatedAt), timeToNano(record.UpdatedAt),
	)
	return err
}

func (s *SQLiteProjectionStore) Knowledge(ctx context.Context, id string) (KnowledgeRecord, bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, instance_id, title, text, origin, document_id, span,
		audience_scope, audience_people_ids, audience_conversation_id, created_at, updated_at FROM v3_knowledge_projections WHERE id = ?`, id)
	if err != nil {
		return KnowledgeRecord{}, false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return KnowledgeRecord{}, false, rows.Err()
	}
	record, err := scanKnowledge(rows)
	return record, true, err
}

func (s *SQLiteProjectionStore) QueryKnowledge(ctx context.Context, query KnowledgeQuery) ([]KnowledgeRecord, error) {
	if query.InstanceID == "" {
		query.InstanceID = "littly"
	}
	if query.Limit <= 0 {
		query.Limit = 5
	}
	if query.ScanLimit <= 0 {
		query.ScanLimit = 300
	}
	if query.MinScore <= 0 {
		query.MinScore = 0.2
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, instance_id, title, text, origin, document_id, span,
		audience_scope, audience_people_ids, audience_conversation_id, created_at, updated_at
		FROM v3_knowledge_projections WHERE instance_id = ? ORDER BY updated_at DESC LIMIT ?`, query.InstanceID, query.ScanLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type scoredKnowledge struct {
		record KnowledgeRecord
		score  float64
	}
	terms := lexicalTerms(query.Text)
	scored := []scoredKnowledge{}
	for rows.Next() {
		record, err := scanKnowledge(rows)
		if err != nil {
			return nil, err
		}
		if !knowledgeVisible(record, query.Viewer) {
			continue
		}
		score := lexicalScore(terms, record.Title+"\n"+record.Text)
		if len(terms) > 0 && score < query.MinScore {
			continue
		}
		scored = append(scored, scoredKnowledge{record: record, score: score})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].record.UpdatedAt.After(scored[j].record.UpdatedAt)
	})
	out := make([]KnowledgeRecord, 0, len(scored))
	for _, item := range scored {
		out = append(out, item.record)
	}
	if len(out) > query.Limit {
		out = out[:query.Limit]
	}
	return out, nil
}

type rowScanner interface{ Scan(dest ...any) error }

func scanMemory(rows rowScanner) (MemoryRecord, error) {
	var record MemoryRecord
	var audienceIDs, sourceIDs string
	var uncertain, pinned int
	var createdAt, updatedAt, lastRecalledAt int64
	err := rows.Scan(&record.ID, &record.InstanceID, &record.Text, &record.Kind, &record.AudienceScope,
		&audienceIDs, &record.AudienceConversationID, &sourceIDs, &record.SourceHash, &record.Confidence, &uncertain, &record.Lifecycle,
		&pinned, &record.RecallCount, &createdAt, &updatedAt, &lastRecalledAt)
	record.AudiencePeopleIDs = unmarshalStrings(audienceIDs)
	record.SourceEventIDs = unmarshalStrings(sourceIDs)
	record.Uncertain = uncertain != 0
	record.Pinned = pinned != 0
	record.CreatedAt = nanoToTime(createdAt)
	record.UpdatedAt = nanoToTime(updatedAt)
	record.LastRecalledAt = nanoToTime(lastRecalledAt)
	return record, err
}

func scanKnowledge(rows rowScanner) (KnowledgeRecord, error) {
	var record KnowledgeRecord
	var audienceIDs string
	var createdAt, updatedAt int64
	err := rows.Scan(&record.ID, &record.InstanceID, &record.Title, &record.Text, &record.Origin,
		&record.DocumentID, &record.Span, &record.AudienceScope, &audienceIDs, &record.AudienceConversationID, &createdAt, &updatedAt)
	record.AudiencePeopleIDs = unmarshalStrings(audienceIDs)
	record.CreatedAt = nanoToTime(createdAt)
	record.UpdatedAt = nanoToTime(updatedAt)
	return record, err
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func timeToNano(value time.Time) int64 {
	if value.IsZero() {
		return 0
	}
	return value.UTC().UnixNano()
}

func nanoToTime(value int64) time.Time {
	if value == 0 {
		return time.Time{}
	}
	return time.Unix(0, value).UTC()
}
