package memory

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/tom6814/littly/internal/littly/store"
)

func openRecallStore(t *testing.T) *store.SQLiteEventStore {
	t.Helper()
	eventStore, err := store.OpenSQLiteEventStore(filepath.Join(t.TempDir(), "littly.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = eventStore.Close() })
	return eventStore
}

func recallEvent(id, conversation, actor, content, audience string, audiencePeople []string, at time.Time) store.SourceEvent {
	return store.SourceEvent{
		ID:                id,
		PersonID:          "littly",
		ConversationID:    conversation,
		ConversationType:  "private",
		Channel:           "test",
		ActorID:           actor,
		PeerID:            actor,
		ParticipantIDs:    []string{actor},
		AudienceScope:     audience,
		AudiencePeopleIDs: audiencePeople,
		Role:              "user",
		Kind:              store.EventKindMessage,
		Content:           content,
		OccurredAt:        at,
		RecordedAt:        at,
	}
}

func seedAudienceEvents(t *testing.T, eventStore store.EventStore) time.Time {
	t.Helper()
	start := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	events := []store.SourceEvent{
		recallEvent("a-private", "conv-a", "person-a", "我明天要参加面试，有点紧张", store.AudienceDyadPrivate, []string{"person-a"}, start),
		recallEvent("b-private", "conv-b", "person-b", "我下周要去旅行", store.AudienceDyadPrivate, []string{"person-b"}, start.Add(time.Second)),
		recallEvent("public", "conv-public", "person-c", "公开发表过面试心得", store.AudienceAgentPublic, nil, start.Add(2*time.Second)),
		recallEvent("group", "group-1", "person-d", "群里说过面试地点", store.AudienceGroupShared, nil, start.Add(3*time.Second)),
		recallEvent("whisper", "internal", "littly", "她偷偷担心面试", store.AudienceAgentPrivate, nil, start.Add(4*time.Second)),
	}
	if _, err := eventStore.AppendEvents(context.Background(), events...); err != nil {
		t.Fatalf("append events: %v", err)
	}
	return start
}

func TestLexicalRecallEnforcesDyadAudience(t *testing.T) {
	eventStore := openRecallStore(t)
	seedAudienceEvents(t, eventStore)
	recaller := NewLexicalRecaller(eventStore)
	items, err := recaller.Recall(context.Background(), RecallQuery{
		InstanceID: "littly",
		Viewer:     Viewer{PeopleID: "person-a", ConversationID: "conv-a"},
		Text:       "面试",
		Limit:      10,
	})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if len(items) == 0 {
		t.Fatal("expected recall items")
	}
	for _, item := range items {
		if item.SourceEventID == "b-private" || item.SourceEventID == "whisper" {
			t.Fatalf("viewer A received forbidden item %+v", item)
		}
	}
	foundA := false
	foundPublic := false
	for _, item := range items {
		foundA = foundA || item.SourceEventID == "a-private"
		foundPublic = foundPublic || item.SourceEventID == "public"
		if item.SourceEventID == "" || item.Text == "" {
			t.Fatalf("item lacks provenance or text: %+v", item)
		}
	}
	if !foundA || !foundPublic {
		t.Fatalf("expected A private and public memories, got %+v", items)
	}
}

func TestLexicalRecallFailsClosedForOtherPersonAndInnerMaterial(t *testing.T) {
	eventStore := openRecallStore(t)
	seedAudienceEvents(t, eventStore)
	recaller := NewLexicalRecaller(eventStore)
	items, err := recaller.Recall(context.Background(), RecallQuery{
		InstanceID: "littly",
		Viewer:     Viewer{PeopleID: "person-b", ConversationID: "conv-b"},
		Text:       "面试 紧张",
		Limit:      10,
	})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	for _, item := range items {
		if item.SourceEventID == "a-private" || item.SourceEventID == "whisper" || item.SourceEventID == "group" {
			t.Fatalf("viewer B received forbidden item %+v", item)
		}
	}
}

func TestLexicalRecallGroupSharedOnlyInsideSameGroup(t *testing.T) {
	eventStore := openRecallStore(t)
	seedAudienceEvents(t, eventStore)
	recaller := NewLexicalRecaller(eventStore)
	inside, err := recaller.Recall(context.Background(), RecallQuery{
		InstanceID: "littly",
		Viewer:     Viewer{PeopleID: "person-d", ConversationID: "group-1"},
		Text:       "面试",
	})
	if err != nil {
		t.Fatalf("inside recall: %v", err)
	}
	foundGroup := false
	for _, item := range inside {
		foundGroup = foundGroup || item.SourceEventID == "group"
	}
	if !foundGroup {
		t.Fatalf("same group did not recall group memory: %+v", inside)
	}
	outside, err := recaller.Recall(context.Background(), RecallQuery{
		InstanceID: "littly",
		Viewer:     Viewer{PeopleID: "person-d", ConversationID: "group-2"},
		Text:       "面试",
	})
	if err != nil {
		t.Fatalf("outside recall: %v", err)
	}
	for _, item := range outside {
		if item.SourceEventID == "group" {
			t.Fatalf("group memory leaked into another group: %+v", outside)
		}
	}
}

func TestLexicalRecallAllowsEmptyResult(t *testing.T) {
	eventStore := openRecallStore(t)
	seedAudienceEvents(t, eventStore)
	recaller := NewLexicalRecaller(eventStore)
	items, err := recaller.Recall(context.Background(), RecallQuery{
		InstanceID: "littly",
		Viewer:     Viewer{PeopleID: "person-a", ConversationID: "conv-a"},
		Text:       "完全无关的量子香蕉",
		MinScore:   0.9,
	})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("empty recall was filled with irrelevant memories: %+v", items)
	}
}

func TestLexicalRecallUsesRecentDyadEpisodesForSocialMemoryQuestions(t *testing.T) {
	eventStore := openRecallStore(t)
	seedAudienceEvents(t, eventStore)
	recaller := NewLexicalRecaller(eventStore)
	items, err := recaller.Recall(context.Background(), RecallQuery{
		InstanceID: "littly",
		Viewer:     Viewer{PeopleID: "person-a", ConversationID: "new-conv-a"},
		Text:       "我是谁？你记得我之前说过什么吗？",
		MinScore:   0.9,
		Limit:      5,
	})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	found := false
	for _, item := range items {
		if item.SourceEventID == "a-private" {
			found = true
		}
		if item.SourceEventID == "b-private" || item.SourceEventID == "whisper" {
			t.Fatalf("social working memory leaked across audience: %+v", item)
		}
	}
	if !found {
		t.Fatalf("social memory question did not recall recent dyad episode: %+v", items)
	}
}

func TestEpisodicSocialRecallQueryPositiveAndNegative(t *testing.T) {
	positive := []string{
		"我是谁？",
		"你记得我什么？",
		"我们之前聊过什么？",
		"我刚才说了什么？",
		"上次我们说到哪？",
		"你上次说了什么？",
		"你之前说过什么？",
		"你认识我吗？",
		"我们是什么关系？",
		"what did I say before?",
	}
	for _, text := range positive {
		if !episodicSocialRecallQuery(text) {
			t.Fatalf("expected social episodic query: %q", text)
		}
	}
	negative := []string{
		"昨天发生了什么天气变化？",
		"之前那部电影上映了吗？",
		"刚才系统更新了什么？",
		"我们明天天气会怎么样？",
		"你记得时间吗？",
		"remember the weather forecast",
	}
	for _, text := range negative {
		if episodicSocialRecallQuery(text) {
			t.Fatalf("ordinary temporal/non-social query wrongly triggered: %q", text)
		}
	}
}

func TestSocialRecallDoesNotInjectDyadMemoryForOrdinaryTimeQuestion(t *testing.T) {
	eventStore := openRecallStore(t)
	seedAudienceEvents(t, eventStore)
	recaller := NewLexicalRecaller(eventStore)
	items, err := recaller.Recall(context.Background(), RecallQuery{
		InstanceID: "littly",
		Viewer:     Viewer{PeopleID: "person-a", ConversationID: "new-conv-a"},
		Text:       "昨天发生了什么天气变化？",
		MinScore:   0.9,
		Limit:      5,
	})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	for _, item := range items {
		if item.SourceEventID == "a-private" {
			t.Fatalf("ordinary time question injected recent dyad memory: %+v", items)
		}
	}
}

func TestDyadMemoryDoesNotEnterGroupPromptRecall(t *testing.T) {
	eventStore := openRecallStore(t)
	seedAudienceEvents(t, eventStore)
	recaller := NewLexicalRecaller(eventStore)
	items, err := recaller.Recall(context.Background(), RecallQuery{
		InstanceID: "littly",
		Viewer:     Viewer{PeopleID: "person-a", ConversationID: "group-1", ConversationType: "group"},
		Text:       "我是谁？你记得我之前说过什么吗？",
		MinScore:   0.9,
		Limit:      10,
	})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	for _, item := range items {
		if item.SourceEventID == "a-private" {
			t.Fatalf("dyad-private memory entered group recall: %+v", items)
		}
	}
}
