package life

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/memory"
	"github.com/tom6814/littly/internal/littly/persona"
	"github.com/tom6814/littly/internal/littly/store"
)

func seedDreamEvents(t *testing.T, eventStore store.EventStore) []store.SourceEvent {
	t.Helper()
	now := time.Date(2026, 3, 8, 21, 0, 0, 0, time.UTC)
	events := []store.SourceEvent{
		{ID: "dream-u1", PersonID: "littly", ConversationID: "conv-a", ConversationType: "private", Channel: "test", ActorID: "person-a", PeerID: "person-a", ParticipantIDs: []string{"person-a"}, AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{"person-a"}, Role: "user", Kind: store.EventKindMessage, Content: "我明天面试，真的很紧张", OccurredAt: now, RecordedAt: now},
		{ID: "dream-a1", PersonID: "littly", ConversationID: "conv-a", ConversationType: "private", Channel: "test", ActorID: "littly", PeerID: "person-a", ParticipantIDs: []string{"person-a", "littly"}, AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{"person-a"}, Role: "assistant", Kind: store.EventKindMessage, Content: "我会明天提醒你，也会陪你准备", OccurredAt: now.Add(time.Minute), RecordedAt: now.Add(time.Minute)},
	}
	out, err := eventStore.AppendEvents(context.Background(), events...)
	if err != nil {
		t.Fatalf("append dream events: %v", err)
	}
	return out
}

func openDreamProjections(t *testing.T) *memory.SQLiteProjectionStore {
	t.Helper()
	projections, err := memory.OpenSQLiteProjectionStore(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatalf("open projections: %v", err)
	}
	t.Cleanup(func() { _ = projections.Close() })
	return projections
}

func dreamModelOutput(t *testing.T, refs []string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"memories": []map[string]any{
			{"text": "A 明天要面试，而且很紧张", "source_event_ids": refs, "confidence": 0.9},
			{"text": "编造证据的记忆", "source_event_ids": []string{"missing"}, "confidence": 0.9},
		},
		"diary":   "今天她告诉我明天要面试，我记住了她的紧张。",
		"whisper": "我明天真的不能忘记。",
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func queueDreamOutput(t *testing.T, model *brain.FakeChatModel, raw string) {
	t.Helper()
	var output dreamOutput
	if err := json.Unmarshal([]byte(raw), &output); err != nil {
		t.Fatalf("test dream output json: %v", err)
	}
	parts := []dreamOutput{
		{Memories: output.Memories},
		{Initiatives: output.Initiatives, Relationships: output.Relationships},
		{Diary: output.Diary, Whisper: output.Whisper},
	}
	tokens := []int64{40, 40, 43}
	for index, part := range parts {
		data, err := json.Marshal(part)
		if err != nil {
			t.Fatal(err)
		}
		model.Queue(brain.ChatResponse{Message: brain.Message{Role: brain.RoleAssistant, Content: string(data)}, Usage: brain.Usage{TotalTokens: tokens[index]}}, nil)
	}
}

func TestDreamRunnerConsolidatesValidatedMemoryDiaryWhisperAndReceipt(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	seedDreamEvents(t, eventStore)
	projections := openDreamProjections(t)
	model := &brain.FakeChatModel{}
	output := dreamModelOutput(t, []string{"dream-u1", "dream-a1"})
	queueDreamOutput(t, model, output)
	clock := kernel.NewVirtualClock(time.Date(2026, 3, 9, 2, 30, 0, 0, time.UTC))
	runner := NewDreamRunner(eventStore, projections, model, clock)
	result, err := runner.Run(ctx, DreamRequest{InstanceID: "littly"})
	if err != nil {
		t.Fatalf("dream run: %v", err)
	}
	if len(result.MemoryIDs) != 1 {
		t.Fatalf("invalid memory was not dropped: %+v", result.MemoryIDs)
	}
	record, found, err := projections.Memory(ctx, result.MemoryIDs[0])
	if err != nil || !found {
		t.Fatalf("memory missing: found=%v err=%v", found, err)
	}
	if record.AudienceScope != store.AudienceDyadPrivate || len(record.SourceEventIDs) != 2 || record.SourceHash == "" {
		t.Fatalf("memory lacks audience/provenance: %+v", record)
	}
	if result.DiaryEventID == "" || result.WhisperEventID == "" {
		t.Fatalf("dream artifacts missing: %+v", result)
	}
	diary, found, _ := eventStore.CurrentEvent(ctx, result.DiaryEventID)
	if !found || diary.AudienceScope != store.AudienceAgentPrivate || diary.Kind != store.EventKindDiary {
		t.Fatalf("diary is not private derived artifact: %+v", diary)
	}
	if result.Contract.Status != store.WorkSucceeded || result.Receipt.Outcome != store.WorkSucceeded || result.Receipt.CostTokens != 123 {
		t.Fatalf("work contract/receipt wrong: contract=%+v receipt=%+v", result.Contract, result.Receipt)
	}
	if len(result.Receipt.ContextSources) != 2 {
		t.Fatalf("receipt lacks context sources: %+v", result.Receipt)
	}
	if len(model.Requests) != 3 || len(model.Requests[0].Messages) < 2 {
		t.Fatalf("dream prompt missing: %+v", model.Requests)
	}
	jobs := map[string]bool{}
	for _, request := range model.Requests {
		jobs[request.Metadata["job"]] = true
	}
	if !jobs["consolidator"] || !jobs["reflection"] || !jobs["artifacts"] {
		t.Fatalf("dream did not run separate bounded jobs: %+v", jobs)
	}
	transcript := model.Requests[0].Messages[1].Content
	if !strings.Contains(transcript, "ME:") || !strings.Contains(transcript, "THEM(person-a):") {
		t.Fatalf("dream transcript did not relabel speakers: %s", transcript)
	}
	for _, want := range []string{"occurred=2026-03-08 21:00:00 UTC", "recorded=2026-03-08 21:00:00 UTC", "precision=exact"} {
		if !strings.Contains(transcript, want) {
			t.Fatalf("dream transcript lacks trusted time metadata %q:\n%s", want, transcript)
		}
	}
}

func TestDreamRunnerDryRunWritesNoDerivedArtifacts(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	seedDreamEvents(t, eventStore)
	projections := openDreamProjections(t)
	model := &brain.FakeChatModel{}
	queueDreamOutput(t, model, dreamModelOutput(t, []string{"dream-u1"}))
	runner := NewDreamRunner(eventStore, projections, model, kernel.NewVirtualClock(time.Date(2026, 3, 9, 2, 30, 0, 0, time.UTC)))
	result, err := runner.Run(ctx, DreamRequest{InstanceID: "littly", DryRun: true, ContractID: "dream-dry"})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if len(result.MemoryIDs) != 1 {
		t.Fatalf("dry run should report planned memory: %+v", result)
	}
	if _, found, _ := projections.Memory(ctx, result.MemoryIDs[0]); found {
		t.Fatal("dry run wrote memory projection")
	}
	if result.DiaryEventID != "" || result.WhisperEventID != "" {
		t.Fatalf("dry run wrote artifacts: %+v", result)
	}
}

func TestDreamRunnerMalformedJSONFailsWithoutWritingMemory(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	seedDreamEvents(t, eventStore)
	projections := openDreamProjections(t)
	model := &brain.FakeChatModel{}
	model.QueueText("这不是 JSON")
	runner := NewDreamRunner(eventStore, projections, model, kernel.NewVirtualClock(time.Date(2026, 3, 9, 2, 30, 0, 0, time.UTC)))
	_, err := runner.Run(ctx, DreamRequest{InstanceID: "littly", ContractID: "dream-bad"})
	if err == nil {
		t.Fatal("expected malformed output error")
	}
	items, err := projections.QueryMemories(ctx, memory.MemoryQuery{InstanceID: "littly", Viewer: memory.Viewer{Internal: true}})
	if err != nil {
		t.Fatalf("query memories: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("failed dream wrote memories: %+v", items)
	}
	contract, found, _ := eventStore.WorkContract(ctx, "dream-bad")
	if !found || contract.Status != store.WorkFailed {
		t.Fatalf("failure contract missing: %+v found=%v", contract, found)
	}
}

func TestDreamHighWatermarkAndRunNextResumeCursor(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	seedDreamEvents(t, eventStore)
	projections := openDreamProjections(t)
	model := &brain.FakeChatModel{}
	late := store.SourceEvent{ID: "dream-late", PersonID: "littly", ConversationID: "conv-a", ConversationType: "private", Channel: "test", ActorID: "person-a", PeerID: "person-a", ParticipantIDs: []string{"person-a"}, AudienceScope: store.AudienceDyadPrivate, AudiencePeopleIDs: []string{"person-a"}, Role: "user", Kind: store.EventKindMessage, Content: "刚刚又补充了一句", OccurredAt: time.Date(2026, 3, 8, 21, 5, 0, 0, time.UTC), RecordedAt: time.Date(2026, 3, 8, 21, 5, 0, 0, time.UTC)}
	model.Handler = func(ctx context.Context, req brain.ChatRequest) (brain.ChatResponse, error) {
		var transcript strings.Builder
		for _, message := range req.Messages {
			transcript.WriteString(message.Content)
		}
		if strings.Contains(transcript.String(), "dream-late") {
			return brain.ChatResponse{Message: brain.Message{Role: brain.RoleAssistant, Content: dreamModelOutput(t, []string{"dream-late"})}}, nil
		}
		if _, err := eventStore.AppendEvents(ctx, late); err != nil {
			return brain.ChatResponse{}, err
		}
		return brain.ChatResponse{Message: brain.Message{Role: brain.RoleAssistant, Content: dreamModelOutput(t, []string{"dream-u1"})}}, nil
	}
	runner := NewDreamRunner(eventStore, projections, model, kernel.NewVirtualClock(time.Date(2026, 3, 9, 2, 30, 0, 0, time.UTC)))
	before, err := eventStore.LatestChangeSeq(ctx)
	if err != nil {
		t.Fatalf("latest change seq: %v", err)
	}
	first, err := runner.RunNext(ctx, DreamRequest{InstanceID: "littly", ContractID: "dream-first"})
	if err != nil {
		t.Fatalf("first dream: %v", err)
	}
	if len(first.InputEventIDs) != 2 {
		t.Fatalf("late event leaked into high-watermark batch: %+v", first.InputEventIDs)
	}
	cursor, err := LatestDreamCursor(ctx, eventStore)
	if err != nil || cursor != before {
		t.Fatalf("success cursor wrong: cursor=%d before=%d err=%v", cursor, before, err)
	}
	second, err := runner.RunNext(ctx, DreamRequest{InstanceID: "littly", ContractID: "dream-second"})
	if err != nil {
		t.Fatalf("second dream: %v", err)
	}
	if len(second.InputEventIDs) != 1 || second.InputEventIDs[0] != "dream-late" {
		t.Fatalf("dream did not resume after proven cursor: %+v", second.InputEventIDs)
	}
}

func TestDreamRunnerReplayAfterPartialWriteDoesNotDuplicateDeterministicArtifacts(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	seedDreamEvents(t, eventStore)
	projections := openDreamProjections(t)
	model := &brain.FakeChatModel{}
	refs := []string{"dream-u1", "dream-a1"}
	output := dreamModelOutput(t, refs)
	queueDreamOutput(t, model, output)
	clock := kernel.NewVirtualClock(time.Date(2026, 3, 9, 2, 30, 0, 0, time.UTC))
	runner := NewDreamRunner(eventStore, projections, model, clock)
	first, err := runner.Run(ctx, DreamRequest{InstanceID: "littly", ContractID: "dream-replay"})
	if err != nil {
		t.Fatal(err)
	}
	queueDreamOutput(t, model, output)
	second, err := runner.Run(ctx, DreamRequest{InstanceID: "littly", ContractID: "dream-replay"})
	if err != nil {
		t.Fatalf("deterministic replay failed: %v", err)
	}
	if model.CallCount() != 3 {
		t.Fatalf("successful dream replay called the model again: %d", model.CallCount())
	}
	if first.DiaryEventID != second.DiaryEventID || first.WhisperEventID != second.WhisperEventID {
		t.Fatalf("artifact ids changed across replay: first=%+v second=%+v", first, second)
	}
	diaries, err := eventStore.CurrentEvents(ctx, store.EventQuery{Kinds: []string{store.EventKindDiary}, Limit: 10})
	if err != nil || len(diaries) != 1 {
		t.Fatalf("replay duplicated diary: %+v err=%v", diaries, err)
	}
	whispers, err := eventStore.CurrentEvents(ctx, store.EventQuery{Kinds: []string{store.EventKindWhisper}, Limit: 10})
	if err != nil || len(whispers) != 1 {
		t.Fatalf("replay duplicated whisper: %+v err=%v", whispers, err)
	}
}

type fakeRelationshipAssessor struct {
	inputs []DreamRelationshipInput
}

func (f *fakeRelationshipAssessor) Assess(ctx context.Context, input DreamRelationshipInput) (DreamRelationshipAssessment, error) {
	f.inputs = append(f.inputs, input)
	return DreamRelationshipAssessment{ID: "rel-test"}, nil
}

func TestDreamRunnerCanFormEvidenceBackedSpeculativeRelationship(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	seedDreamEvents(t, eventStore)
	projections := openDreamProjections(t)
	model := &brain.FakeChatModel{}
	queueDreamOutput(t, model, `{"memories":[],"initiatives":[],"relationships":[{"person_id":"person-a","tier":"acquaintance","relationship":"熟人","summary":"我只是在猜测她在意小周，还没有确认","source_event_ids":["dream-a1"],"certainty":"speculative","confirmation_question":"小周和你是什么关系？"}],"diary":"","whisper":""}`)
	assessor := &fakeRelationshipAssessor{}
	runner := NewDreamRunner(eventStore, projections, model, kernel.NewVirtualClock(time.Date(2026, 3, 9, 2, 30, 0, 0, time.UTC)))
	runner.SetRelationshipAssessor(assessor)
	result, err := runner.Run(ctx, DreamRequest{InstanceID: "littly", ContractID: "dream-relationships"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.RelationshipIDs) != 1 || len(assessor.inputs) != 1 {
		t.Fatalf("relationship assessment missing: result=%+v inputs=%+v", result.RelationshipIDs, assessor.inputs)
	}
	input := assessor.inputs[0]
	if input.PersonID != "person-a" || input.Certainty != "speculative" || input.ConfirmationQuestion == "" || len(input.SourceEventIDs) != 1 {
		t.Fatalf("relationship input wrong: %+v", input)
	}
}

func TestDreamRunnerCreatesOnlyEvidenceBackedSelfInitiatives(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	seedDreamEvents(t, eventStore)
	projections := openDreamProjections(t)
	personaStore, err := persona.OpenSQLiteStore(filepath.Join(t.TempDir(), "persona.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = personaStore.Close() })
	model := &brain.FakeChatModel{}
	output := `{"memories":[],"initiatives":[
		{"text":"我想整理自己的读书笔记","source_event_ids":["dream-a1"]},
		{"text":"我想联系她，问问她准备得怎么样","source_event_ids":["dream-a1"]},
		{"text":"我想帮你整理读书笔记","source_event_ids":["dream-a1"]},
		{"text":"我想研究星星","source_event_ids":["missing"]}
	],"diary":"","whisper":""}`
	queueDreamOutput(t, model, output)
	runner := NewDreamRunner(eventStore, projections, model, kernel.NewVirtualClock(time.Date(2026, 3, 9, 2, 30, 0, 0, time.UTC)))
	runner.SetPersonaStore(personaStore)
	result, err := runner.Run(ctx, DreamRequest{InstanceID: "littly", ContractID: "dream-initiatives"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.InitiativeIDs) != 2 {
		t.Fatalf("invalid initiatives were not rejected: %+v", result.InitiativeIDs)
	}
	kinds := map[string]string{}
	for _, id := range result.InitiativeIDs {
		goal, found, err := personaStore.Goal(ctx, id)
		if err != nil || !found {
			t.Fatalf("evidence-backed initiative missing: %+v found=%v err=%v", goal, found, err)
		}
		kinds[goal.Kind] = goal.Kind
	}
	if kinds["self_project"] == "" || kinds["social_outreach"] == "" {
		t.Fatalf("dream initiative kinds wrong: %+v", kinds)
	}
	queueDreamOutput(t, model, output)
	replay, err := runner.Run(ctx, DreamRequest{InstanceID: "littly", ContractID: "dream-initiatives-replay"})
	if err != nil {
		t.Fatal(err)
	}
	if len(replay.InitiativeIDs) != 0 {
		t.Fatalf("same initiative duplicated across dream batches: %+v", replay.InitiativeIDs)
	}
	goals, err := personaStore.Goals(ctx, persona.GoalQuery{InstanceID: "littly", Limit: 10})
	if err != nil || len(goals) != 2 {
		t.Fatalf("dream initiatives duplicated: %+v err=%v", goals, err)
	}
}

func TestDreamTranscriptUsesEventTimeOrder(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	base := time.Date(2026, 3, 10, 20, 0, 0, 0, time.UTC)
	for _, event := range []store.SourceEvent{
		{ID: "ingested-first-later", PersonID: "littly", Role: "user", Kind: store.EventKindMessage, Content: "后发生但先入库", ActorID: "person-a", AudienceScope: store.AudienceAgentPublic, OccurredAt: base.Add(2 * time.Hour), RecordedAt: base.Add(2 * time.Hour)},
		{ID: "ingested-second-earlier", PersonID: "littly", Role: "user", Kind: store.EventKindMessage, Content: "先发生但后入库", ActorID: "person-a", AudienceScope: store.AudienceAgentPublic, OccurredAt: base, RecordedAt: base.Add(3 * time.Hour)},
	} {
		if _, err := eventStore.AppendEvents(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	projections := openDreamProjections(t)
	model := &brain.FakeChatModel{}
	queueDreamOutput(t, model, dreamModelOutput(t, []string{"ingested-second-earlier", "ingested-first-later"}))
	runner := NewDreamRunner(eventStore, projections, model, kernel.NewVirtualClock(base.Add(4*time.Hour)))
	if _, err := runner.Run(ctx, DreamRequest{InstanceID: "littly", ContractID: "dream-time-order"}); err != nil {
		t.Fatal(err)
	}
	transcript := model.Requests[0].Messages[1].Content
	if strings.Index(transcript, "[ingested-second-earlier]") > strings.Index(transcript, "[ingested-first-later]") {
		t.Fatalf("dream did not sort transcript by trusted event time:\n%s", transcript)
	}
}

func TestDreamArtifactPromptSeparatesWritingTimeFromExperienceTime(t *testing.T) {
	ctx := context.Background()
	eventStore := openLifeEventStore(t)
	seedDreamEvents(t, eventStore)
	projections := openDreamProjections(t)
	model := &brain.FakeChatModel{}
	queueDreamOutput(t, model, dreamModelOutput(t, []string{"dream-u1"}))
	runner := NewDreamRunner(eventStore, projections, model, kernel.NewVirtualClock(time.Date(2026, 3, 9, 2, 0, 0, 0, time.UTC)))
	if _, err := runner.Run(ctx, DreamRequest{InstanceID: "littly", ContractID: "dream-time-semantic"}); err != nil {
		t.Fatal(err)
	}
	artifactPrompt := model.Requests[2].Messages[0].Content
	if !strings.Contains(artifactPrompt, "日记写作时间") || !strings.Contains(artifactPrompt, "occurred/precision") {
		t.Fatalf("artifact prompt does not separate writing and experience time: %s", artifactPrompt)
	}
}

func TestDreamTranscriptKeepsUnknownTimeUnknown(t *testing.T) {
	var transcript strings.Builder
	writeDreamTranscriptEvent(&transcript, store.SourceEvent{ID: "unknown-time", PersonID: "littly", Role: "user", Kind: store.EventKindMessage, Content: "时间不明", ActorID: "person-a", RecordedAt: time.Date(2026, 3, 9, 1, 0, 0, 0, time.UTC), TimePrecision: store.PrecisionUnknown})
	text := transcript.String()
	if !strings.Contains(text, "occurred=unknown") || !strings.Contains(text, "precision=unknown") {
		t.Fatalf("unknown event time was falsified: %s", text)
	}
}

func TestDreamArtifactParserIgnoresUnusedNonEvidenceArrays(t *testing.T) {
	raw := `{"memories":["一段回忆文本"],"initiatives":["一个意愿"],"relationships":["一段关系"],"diary":"今天发生的事我还记得。","whisper":"我想再确认一次。"}`
	output, err := parseDreamOutputForJob(raw, "artifacts")
	if err != nil {
		t.Fatalf("artifact output rejected because unused arrays were model-noisy: %v", err)
	}
	if output.Diary == "" || output.Whisper == "" {
		t.Fatalf("artifact fields missing: %+v", output)
	}
	if len(output.Memories) != 0 || len(output.Initiatives) != 0 || len(output.Relationships) != 0 {
		t.Fatalf("artifact job imported fields it does not own: %+v", output)
	}
	if _, err := parseDreamOutputForJob(raw, "consolidator"); err == nil {
		t.Fatal("consolidator accepted memory rows without structured evidence refs")
	}
}
