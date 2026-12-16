package memory

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/store"
)

func openProjectionStore(t *testing.T) *SQLiteProjectionStore {
	t.Helper()
	projections, err := OpenSQLiteProjectionStore(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatalf("open projections: %v", err)
	}
	t.Cleanup(func() { _ = projections.Close() })
	return projections
}

func projectionTime() time.Time {
	return time.Date(2026, 3, 8, 22, 0, 0, 0, time.UTC)
}

func memoryRecord(id, text, audience string, people []string, conversation string) MemoryRecord {
	at := projectionTime()
	return MemoryRecord{
		ID: id, InstanceID: "littly", Text: text, Kind: "semantic",
		AudienceScope: audience, AudiencePeopleIDs: people, AudienceConversationID: conversation,
		SourceEventIDs: []string{"evt-" + id}, SourceHash: "hash-" + id,
		Confidence: 0.8, Lifecycle: MemoryActive, CreatedAt: at, UpdatedAt: at,
	}
}

func TestMemoryProjectionRequiresEvidenceProvenance(t *testing.T) {
	projections := openProjectionStore(t)
	record := memoryRecord("no-evidence", "没有证据的记忆", store.AudienceAgentPublic, nil, "")
	record.SourceEventIDs = nil
	if err := projections.PutMemory(context.Background(), record); err == nil {
		t.Fatal("memory without source events was accepted")
	}
	knowledge := KnowledgeRecord{
		ID: "knowledge-no-span", InstanceID: "littly", Text: "外部知识",
		DocumentID: "doc-1", AudienceScope: store.AudienceAgentPublic,
		CreatedAt: projectionTime(), UpdatedAt: projectionTime(),
	}
	if err := projections.PutKnowledge(context.Background(), knowledge); err == nil {
		t.Fatal("knowledge without span was accepted")
	}
}

func TestProjectionRecallUsesAudienceAndHotColdSignals(t *testing.T) {
	ctx := context.Background()
	projections := openProjectionStore(t)
	privateA := memoryRecord("a", "A 告诉过我她害怕面试", store.AudienceDyadPrivate, []string{"person-a"}, "")
	privateB := memoryRecord("b", "B 告诉过我他害怕面试", store.AudienceDyadPrivate, []string{"person-b"}, "")
	public := memoryRecord("public", "公开文章里有一句面试建议", store.AudienceAgentPublic, nil, "")
	public.Pinned = true
	for _, record := range []MemoryRecord{privateA, privateB, public} {
		if err := projections.PutMemory(ctx, record); err != nil {
			t.Fatalf("put memory: %v", err)
		}
	}
	viewerA := Viewer{PeopleID: "person-a", ConversationID: "conv-a"}
	items, err := projections.QueryMemories(ctx, MemoryQuery{
		InstanceID: "littly", Viewer: viewerA, Text: "面试", Limit: 10,
	})
	if err != nil {
		t.Fatalf("query memories: %v", err)
	}
	foundA, foundPublic := false, false
	for _, item := range items {
		if item.ID == "b" {
			t.Fatalf("private memory leaked across people: %+v", items)
		}
		foundA = foundA || item.ID == "a"
		foundPublic = foundPublic || item.ID == "public"
	}
	if !foundA || !foundPublic {
		t.Fatalf("expected private A and public memory, got %+v", items)
	}
	if items[0].ID != "public" {
		t.Fatalf("pinned/hot memory did not rank first: %+v", items)
	}
}

func TestProjectionGroupMemoryStaysInsideSameConversation(t *testing.T) {
	ctx := context.Background()
	projections := openProjectionStore(t)
	record := memoryRecord("group", "群里聊过面试地点", store.AudienceGroupShared, nil, "group-1")
	if err := projections.PutMemory(ctx, record); err != nil {
		t.Fatalf("put group memory: %v", err)
	}
	inside, err := projections.QueryMemories(ctx, MemoryQuery{
		InstanceID: "littly", Viewer: Viewer{PeopleID: "person-d", ConversationID: "group-1"}, Text: "面试",
	})
	if err != nil || len(inside) != 1 {
		t.Fatalf("same group should recall memory: items=%+v err=%v", inside, err)
	}
	outside, err := projections.QueryMemories(ctx, MemoryQuery{
		InstanceID: "littly", Viewer: Viewer{PeopleID: "person-d", ConversationID: "group-2"}, Text: "面试",
	})
	if err != nil {
		t.Fatalf("outside query: %v", err)
	}
	if len(outside) != 0 {
		t.Fatalf("group memory leaked outside group: %+v", outside)
	}
}

func TestProjectionRecallerTouchesMemoryWithInjectedClock(t *testing.T) {
	ctx := context.Background()
	projections := openProjectionStore(t)
	record := memoryRecord("hot", "她记得那次深夜谈话", store.AudienceAgentPublic, nil, "")
	if err := projections.PutMemory(ctx, record); err != nil {
		t.Fatalf("put memory: %v", err)
	}
	clock := kernel.NewVirtualClock(projectionTime())
	recaller := NewProjectionRecaller(projections, clock)
	items, err := recaller.Recall(ctx, RecallQuery{
		InstanceID: "littly", Viewer: Viewer{PeopleID: "person-a"}, Text: "深夜谈话",
	})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if len(items) != 1 || items[0].SourceEventID != "evt-hot" || len(items[0].SourceEventIDs) != 1 {
		t.Fatalf("projection recall lacks provenance: %+v", items)
	}
	stored, found, err := projections.Memory(ctx, "hot")
	if err != nil || !found {
		t.Fatalf("stored memory missing: found=%v err=%v", found, err)
	}
	if stored.RecallCount != 1 || !stored.LastRecalledAt.Equal(clock.Now()) {
		t.Fatalf("recall touch did not use injected clock: %+v", stored)
	}
}

func TestMemoryProjectionInvalidationMarksCitingMemoryStale(t *testing.T) {
	ctx := context.Background()
	projections := openProjectionStore(t)
	record := memoryRecord("stale", "一个后来被修改的事实", store.AudienceAgentPublic, nil, "")
	if err := projections.PutMemory(ctx, record); err != nil {
		t.Fatalf("put memory: %v", err)
	}
	at := projectionTime().Add(time.Hour)
	count, err := projections.MarkStaleCiting(ctx, "evt-stale", at)
	if err != nil {
		t.Fatalf("mark stale: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected one stale memory, got %d", count)
	}
	items, err := projections.QueryMemories(ctx, MemoryQuery{
		InstanceID: "littly", Viewer: Viewer{PeopleID: "person-a"}, Text: "事实",
	})
	if err != nil {
		t.Fatalf("query stale: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("stale memory remained visible: %+v", items)
	}
}

func TestKnowledgeProjectionIsSeparateAndDocumentScoped(t *testing.T) {
	ctx := context.Background()
	projections := openProjectionStore(t)
	record := KnowledgeRecord{
		ID: "k1", InstanceID: "littly", Title: "睡眠研究", Text: "睡眠不足会影响情绪调节",
		Origin: "paper", DocumentID: "doc-sleep", Span: "p.12 para.2", AudienceScope: store.AudienceAgentPublic,
		CreatedAt: projectionTime(), UpdatedAt: projectionTime(),
	}
	if err := projections.PutKnowledge(ctx, record); err != nil {
		t.Fatalf("put knowledge: %v", err)
	}
	items, err := projections.QueryKnowledge(ctx, KnowledgeQuery{
		InstanceID: "littly", Viewer: Viewer{PeopleID: "person-a"}, Text: "睡眠 情绪",
	})
	if err != nil {
		t.Fatalf("query knowledge: %v", err)
	}
	if len(items) != 1 || items[0].DocumentID != "doc-sleep" || items[0].Span == "" {
		t.Fatalf("knowledge lacks document/span provenance: %+v", items)
	}
	memories, err := projections.QueryMemories(ctx, MemoryQuery{
		InstanceID: "littly", Viewer: Viewer{PeopleID: "person-a"}, Text: "睡眠 情绪",
	})
	if err != nil {
		t.Fatalf("query memories: %v", err)
	}
	if len(memories) != 0 {
		t.Fatalf("knowledge automatically became memory: %+v", memories)
	}
}

func TestSQLiteProjectionStorePersistsAcrossReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "memory.db")
	projections, err := OpenSQLiteProjectionStore(path)
	if err != nil {
		t.Fatalf("open projections: %v", err)
	}
	record := memoryRecord("persist", "持久记忆", store.AudienceAgentPublic, nil, "")
	if err := projections.PutMemory(ctx, record); err != nil {
		t.Fatalf("put memory: %v", err)
	}
	if err := projections.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	reopened, err := OpenSQLiteProjectionStore(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	stored, found, err := reopened.Memory(ctx, "persist")
	if err != nil || !found {
		t.Fatalf("persisted memory missing: found=%v err=%v", found, err)
	}
	if stored.Text != "持久记忆" || stored.SourceHash != record.SourceHash {
		t.Fatalf("persisted memory drifted: %+v", stored)
	}
}

func TestHybridRecallPrefersProjectionAndFillsFromRawSources(t *testing.T) {
	ctx := context.Background()
	eventStore := openRecallStore(t)
	seedAudienceEvents(t, eventStore)
	projections := openProjectionStore(t)
	consolidated := memoryRecord("consolidated", "A 对面试感到紧张", store.AudienceDyadPrivate, []string{"person-a"}, "")
	if err := projections.PutMemory(ctx, consolidated); err != nil {
		t.Fatalf("put memory: %v", err)
	}
	clock := kernel.NewVirtualClock(projectionTime())
	hybrid := NewHybridRecaller(NewProjectionRecaller(projections, clock), NewLexicalRecaller(eventStore))
	items, err := hybrid.Recall(ctx, RecallQuery{
		InstanceID: "littly", Viewer: Viewer{PeopleID: "person-a", ConversationID: "conv-a"},
		Text: "面试", Limit: 3,
	})
	if err != nil {
		t.Fatalf("hybrid recall: %v", err)
	}
	if len(items) == 0 || items[0].Text != "A 对面试感到紧张" {
		t.Fatalf("projection was not preferred: %+v", items)
	}
	if len(items) < 2 {
		t.Fatalf("raw fallback did not fill gaps: %+v", items)
	}
}

func TestProjectionsRebuildFromArchivedProjectionArtifacts(t *testing.T) {
	ctx := context.Background()
	events, err := store.OpenSQLiteEventStore(filepath.Join(t.TempDir(), "events.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	projections := openProjectionStore(t)
	at := projectionTime()
	evidence := store.SourceEvent{
		ID: "evidence-rebuild", PersonID: "littly", ConversationID: "conv-a", ActorID: "person-a", PeerID: "person-a",
		AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{"person-a"}, Role: "user", Kind: store.EventKindMessage,
		Content: "我喜欢下雨天", OccurredAt: at, RecordedAt: at,
	}
	if _, err := events.AppendEvents(ctx, evidence); err != nil {
		t.Fatal(err)
	}
	record := memoryRecord("mem-rebuild", "A 喜欢下雨天", store.AudienceDyadPrivate, []string{"person-a"}, "conv-a")
	record.SourceEventIDs = []string{"evidence-rebuild"}
	if _, err := events.AppendEvents(ctx, MemoryProjectionEvent("littly", "dream-rebuild", record, at.Add(time.Minute))); err != nil {
		t.Fatal(err)
	}
	knowledge := KnowledgeRecord{ID: "know-rebuild", InstanceID: "littly", Title: "天气", Text: "雨天是降水天气", Origin: "web", DocumentID: "doc-rain", Span: "p1", AudienceScope: store.AudienceAgentPublic, CreatedAt: at, UpdatedAt: at}
	if _, err := events.AppendEvents(ctx, KnowledgeIngestEvent(knowledge, at.Add(time.Minute))); err != nil {
		t.Fatal(err)
	}
	stats, err := RebuildProjections(ctx, events, projections, "littly")
	if err != nil {
		t.Fatal(err)
	}
	if stats.Memories != 1 || stats.Knowledge != 1 || stats.StaleMemories != 0 {
		t.Fatalf("rebuild stats wrong: %+v", stats)
	}
	rebuilt, found, err := projections.Memory(ctx, "mem-rebuild")
	if err != nil || !found || rebuilt.Text != record.Text || rebuilt.Lifecycle != MemoryActive {
		t.Fatalf("rebuilt memory wrong: %+v found=%v err=%v", rebuilt, found, err)
	}
	rebuiltKnowledge, found, err := projections.Knowledge(ctx, "know-rebuild")
	if err != nil || !found || rebuiltKnowledge.Text != knowledge.Text {
		t.Fatalf("rebuilt knowledge wrong: %+v found=%v err=%v", rebuiltKnowledge, found, err)
	}
	if _, err := events.AppendRevision(ctx, store.EventRevision{
		ID: "rev-tombstone-rebuild", EventID: "evidence-rebuild", Kind: store.RevisionTombstone,
		Reason: "person asked to forget", ActorID: "person-a", RecordedAt: at.Add(2 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	stats, err = RebuildProjections(ctx, events, projections, "littly")
	if err != nil {
		t.Fatal(err)
	}
	if stats.StaleMemories != 1 {
		t.Fatalf("tombstoned evidence did not stale memory: %+v", stats)
	}
	rebuilt, found, err = projections.Memory(ctx, "mem-rebuild")
	if err != nil || !found || rebuilt.Lifecycle != MemoryStale {
		t.Fatalf("stale rebuilt memory wrong: %+v found=%v err=%v", rebuilt, found, err)
	}
}

func TestProjectionRecallUsesSourceEventTimeNotProjectionUpdateTime(t *testing.T) {
	ctx := context.Background()
	events := openRecallStore(t)
	oldAt := time.Date(2025, 11, 3, 21, 0, 0, 0, time.UTC)
	newerAt := time.Date(2026, 1, 8, 9, 30, 0, 0, time.UTC)
	for _, ev := range []store.SourceEvent{
		{ID: "evt-time-a", PersonID: "littly", Role: "user", Kind: store.EventKindMessage, Content: "几个月前的事", AudienceScope: store.AudienceAgentPublic, OccurredAt: oldAt, RecordedAt: oldAt.Add(time.Minute), TimePrecision: store.PrecisionMinute},
		{ID: "evt-time-b", PersonID: "littly", Role: "user", Kind: store.EventKindMessage, Content: "后来的事", AudienceScope: store.AudienceAgentPublic, OccurredAt: newerAt, RecordedAt: newerAt.Add(time.Minute), TimePrecision: store.PrecisionDay},
	} {
		if _, err := events.AppendEvents(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	projections := openProjectionStore(t)
	record := memoryRecord("time-truth", "一段跨时间的经历", store.AudienceAgentPublic, nil, "")
	record.SourceEventIDs = []string{"evt-time-a", "evt-time-b"}
	if err := projections.PutMemory(ctx, record); err != nil {
		t.Fatal(err)
	}
	recaller := NewProjectionRecaller(projections, kernel.NewVirtualClock(projectionTime()))
	recaller.SetEventStore(events)
	items, err := recaller.Recall(ctx, RecallQuery{InstanceID: "littly", Viewer: Viewer{PeopleID: "person-a"}, Text: "跨时间"})
	if err != nil || len(items) != 1 {
		t.Fatalf("recall failed: %+v err=%v", items, err)
	}
	if !items[0].OccurredAt.Equal(oldAt) || !items[0].OccurredAtEnd.Equal(newerAt) {
		t.Fatalf("memory used wrong occurrence span: %+v", items[0])
	}
	if items[0].OccurredAt.Equal(record.UpdatedAt) {
		t.Fatalf("projection update time masqueraded as occurrence time: %+v", items[0])
	}
	if items[0].TimePrecision != store.PrecisionDay {
		t.Fatalf("aggregate precision was upgraded instead of using least precise source: %+v", items[0])
	}
}
