package memory

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

func openPostgresProjectionStoreForTest(t *testing.T) *PostgresProjectionStore {
	t.Helper()
	dsn := os.Getenv("LITTLY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("LITTLY_TEST_POSTGRES_DSN not set")
	}
	projections, err := OpenPostgresProjectionStore(dsn)
	if err != nil {
		t.Fatalf("open postgres projection store: %v", err)
	}
	t.Cleanup(func() { _ = projections.Close() })
	return projections
}

func TestPostgresProjectionStorePersistsMemoryAndKnowledge(t *testing.T) {
	projections := openPostgresProjectionStoreForTest(t)
	ctx := context.Background()
	now := time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)
	suffix := now.Format("150405")
	memory := MemoryRecord{
		ID: "pg_memory_" + suffix, InstanceID: "pg_instance", Text: "主人喜欢安静的音乐", Kind: "semantic",
		AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{"owner"}, SourceEventIDs: []string{"ev1"},
		SourceHash: "hash", Confidence: 0.8, Lifecycle: MemoryActive, CreatedAt: now, UpdatedAt: now,
	}
	if err := projections.PutMemory(ctx, memory); err != nil {
		t.Fatalf("put memory: %v", err)
	}
	viewer := Viewer{PeopleID: "owner", ConversationID: "dyad"}
	memories, err := projections.QueryMemories(ctx, MemoryQuery{InstanceID: "pg_instance", Viewer: viewer, Text: "安静 音乐"})
	if err != nil || len(memories) != 1 || memories[0].ID != memory.ID {
		t.Fatalf("memory query wrong: %+v err=%v", memories, err)
	}
	if err := projections.TouchMemories(ctx, []string{memory.ID}, now.Add(time.Minute)); err != nil {
		t.Fatalf("touch memory: %v", err)
	}
	count, err := projections.MarkStaleCiting(ctx, "ev1", now.Add(2*time.Minute))
	if err != nil || count != 1 {
		t.Fatalf("mark stale count=%d err=%v", count, err)
	}
	knowledge := KnowledgeRecord{
		ID: "pg_knowledge_" + suffix, InstanceID: "pg_instance", Title: "阅读笔记", Text: "外部文档说睡眠很重要",
		Origin: "document", DocumentID: "doc1", Span: "p1", AudienceScope: store.AudienceDyadPrivate,
		AudiencePeopleIDs: []string{"owner"}, CreatedAt: now, UpdatedAt: now,
	}
	if err := projections.PutKnowledge(ctx, knowledge); err != nil {
		t.Fatalf("put knowledge: %v", err)
	}
	items, err := projections.QueryKnowledge(ctx, KnowledgeQuery{InstanceID: "pg_instance", Viewer: viewer, Text: "睡眠"})
	if err != nil || len(items) != 1 || items[0].DocumentID != "doc1" {
		t.Fatalf("knowledge query wrong: %+v err=%v", items, err)
	}
}
