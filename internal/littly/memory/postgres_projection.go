package memory

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/felinics/memoh/internal/littly/storeutil"
)

// PostgresProjectionStore persists rebuildable memory/knowledge projections.
// These tables are derived state and may be rebuilt from SourceEvents; their
// mutability is not a violation of append-only truth.
type PostgresProjectionStore struct {
	db storeutil.PostgresDB
}

func OpenPostgresProjectionStore(dsn string) (*PostgresProjectionStore, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, fmt.Errorf("postgres projection store dsn is required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	store := &PostgresProjectionStore{db: storeutil.PostgresDB{DB: db}}
	if err := store.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *PostgresProjectionStore) Close() error { return s.db.Close() }

func (s *PostgresProjectionStore) migrate() error {
	statements := []string{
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
			uncertain BIGINT NOT NULL,
			lifecycle TEXT NOT NULL,
			pinned BIGINT NOT NULL,
			recall_count BIGINT NOT NULL,
			created_at BIGINT NOT NULL,
			updated_at BIGINT NOT NULL,
			last_recalled_at BIGINT NOT NULL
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
			created_at BIGINT NOT NULL,
			updated_at BIGINT NOT NULL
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

func (s *PostgresProjectionStore) ResetProjections(ctx context.Context, instanceID string) error {
	if strings.TrimSpace(instanceID) == "" {
		return fmt.Errorf("projection reset instance id is required")
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM v3_memory_projections WHERE instance_id = ?`, instanceID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM v3_knowledge_projections WHERE instance_id = ?`, instanceID)
	return err
}

func (s *PostgresProjectionStore) PutMemory(ctx context.Context, record MemoryRecord) error {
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

func (s *PostgresProjectionStore) Memory(ctx context.Context, id string) (MemoryRecord, bool, error) {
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

func (s *PostgresProjectionStore) QueryMemories(ctx context.Context, query MemoryQuery) ([]MemoryRecord, error) {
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

func (s *PostgresProjectionStore) MemoriesCiting(ctx context.Context, eventID string) ([]MemoryRecord, error) {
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

func (s *PostgresProjectionStore) MarkStaleCiting(ctx context.Context, eventID string, at time.Time) (int, error) {
	records, err := s.MemoriesCiting(ctx, eventID)
	if err != nil {
		return 0, err
	}
	rawTx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	tx := storeutil.PostgresTx{Tx: rawTx}
	count := 0
	for _, record := range records {
		if record.Lifecycle != MemoryActive {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE v3_memory_projections SET lifecycle = ?, updated_at = ? WHERE id = ?`, MemoryStale, timeToNano(at), record.ID); err != nil {
			_ = rawTx.Rollback()
			return count, err
		}
		count++
	}
	return count, rawTx.Commit()
}

func (s *PostgresProjectionStore) TouchMemories(ctx context.Context, ids []string, at time.Time) error {
	rawTx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	tx := storeutil.PostgresTx{Tx: rawTx}
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE v3_memory_projections SET recall_count = recall_count + 1, last_recalled_at = ? WHERE id = ?`, timeToNano(at), id); err != nil {
			_ = rawTx.Rollback()
			return err
		}
	}
	return rawTx.Commit()
}

func (s *PostgresProjectionStore) PutKnowledge(ctx context.Context, record KnowledgeRecord) error {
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

func (s *PostgresProjectionStore) Knowledge(ctx context.Context, id string) (KnowledgeRecord, bool, error) {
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

func (s *PostgresProjectionStore) QueryKnowledge(ctx context.Context, query KnowledgeQuery) ([]KnowledgeRecord, error) {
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
