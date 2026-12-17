package life

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/memory"
	"github.com/tom6814/littly/internal/littly/persona"
	"github.com/tom6814/littly/internal/littly/store"
)

// DreamRequest is one resumable consolidation batch. UntilChangeSeq is the
// high-watermark snapshot: events/revisions appended after it belong to the
// next batch even if they arrive while this one is running.
type DreamRequest struct {
	InstanceID     string
	SinceChangeSeq int64
	BatchLimit     int
	DryRun         bool
	ContractID     string
}

type DreamResult struct {
	Contract        store.WorkContract
	Receipt         store.ChangeReceipt
	MemoryIDs       []string
	InitiativeIDs   []string
	RelationshipIDs []string
	DiaryEventID    string
	WhisperEventID  string
	InputEventIDs   []string
	UntilChangeSeq  int64
	CostTokens      int64
	DryRun          bool
}

// DreamRunner is the only writer allowed to consolidate raw events into
// semantic memory. Its write scope is explicit: memory projection, diary,
// whisper and work receipts; it cannot rewrite source events or persona.
type DreamRelationshipInput struct {
	InstanceID           string
	PersonID             string
	Tier                 string
	Relationship         string
	Boundaries           string
	Summary              string
	SourceEventIDs       []string
	Certainty            string
	ConfirmationQuestion string
	CreatedBy            string
}

type DreamRelationshipAssessment struct {
	ID string
}

type RelationshipAssessor interface {
	Assess(ctx context.Context, input DreamRelationshipInput) (DreamRelationshipAssessment, error)
}

type DreamRunner struct {
	events      store.EventStore
	projections memory.ProjectionStore
	persona     persona.Store
	assessor    RelationshipAssessor
	model       brain.ChatModel
	clock       kernel.Clock
}

// SetPersonaStore enables evidence-backed autonomous initiative extraction.
// It is optional so narrow unit tests can exercise memory consolidation alone;
// production runtime wiring must provide it.
func (r *DreamRunner) SetPersonaStore(personaStore persona.Store) {
	r.persona = personaStore
}

// SetRelationshipAssessor lets Dream turn repeated relational evidence into
// her own mutable understanding of people. Certainty is epistemic, not a gate.
func (r *DreamRunner) SetRelationshipAssessor(assessor RelationshipAssessor) {
	r.assessor = assessor
}

func NewDreamRunner(events store.EventStore, projections memory.ProjectionStore, model brain.ChatModel, clock kernel.Clock) *DreamRunner {
	if events == nil || projections == nil || model == nil || clock == nil {
		panic("life: dream runner requires event store, projections, model and clock")
	}
	return &DreamRunner{events: events, projections: projections, model: model, clock: clock}
}

// LatestDreamCursor returns the highest high-watermark proven by a succeeded
// dream receipt. A failed or interrupted batch never advances the cursor.
func LatestDreamCursor(ctx context.Context, events store.EventStore) (int64, error) {
	contracts, err := events.WorkContracts(ctx, store.WorkQuery{Kind: "dream", Status: store.WorkSucceeded, Limit: 50})
	if err != nil {
		return 0, err
	}
	var cursor int64
	for _, contract := range contracts {
		if value, ok := numberMetadata(contract.Metadata["until_change_seq"]); ok && value > cursor {
			cursor = value
		}
	}
	return cursor, nil
}

func numberMetadata(raw any) (int64, bool) {
	switch value := raw.(type) {
	case int64:
		return value, true
	case int:
		return int64(value), true
	case float64:
		return int64(value), true
	default:
		return 0, false
	}
}

// RunNext resumes from the latest proven dream cursor. It is the normal
// scheduled entrypoint; Run remains useful for explicit replay/dry-run ranges.
func (r *DreamRunner) RunNext(ctx context.Context, request DreamRequest) (DreamResult, error) {
	if request.SinceChangeSeq == 0 {
		cursor, err := LatestDreamCursor(ctx, r.events)
		if err != nil {
			return DreamResult{}, err
		}
		request.SinceChangeSeq = cursor
	}
	return r.Run(ctx, request)
}

func (r *DreamRunner) Run(ctx context.Context, request DreamRequest) (DreamResult, error) {
	if request.InstanceID == "" {
		request.InstanceID = "littly"
	}
	if request.BatchLimit <= 0 {
		request.BatchLimit = 100
	}
	ctx, corrID := kernel.EnsureCorrelationID(ctx)
	highWatermark, err := r.events.LatestChangeSeq(ctx)
	if err != nil {
		return DreamResult{}, err
	}
	contractID := request.ContractID
	if contractID == "" {
		contractID = fmt.Sprintf("dream_%s_%d_%d", request.InstanceID, request.SinceChangeSeq, highWatermark)
	}
	if existing, found, err := r.events.WorkContract(ctx, contractID); err != nil {
		return DreamResult{}, err
	} else if found && existing.Status == store.WorkSucceeded && existing.Metadata["dry_run"] == request.DryRun {
		receipts, err := r.events.WorkReceipts(ctx, contractID)
		if err != nil {
			return DreamResult{}, err
		}
		result := DreamResult{Contract: existing, UntilChangeSeq: highWatermark, DryRun: request.DryRun, DiaryEventID: contractID + "_diary", WhisperEventID: contractID + "_whisper"}
		if len(receipts) > 0 {
			receipt := receipts[len(receipts)-1]
			result.Receipt = receipt
			result.CostTokens = receipt.CostTokens
			result.InputEventIDs = append([]string(nil), receipt.ContextSources...)
			if receipt.ArtifactRef != "" {
				result.MemoryIDs = strings.Split(receipt.ArtifactRef, ",")
			}
		}
		return result, nil
	}
	now := r.clock.Now()
	contract := store.WorkContract{
		ID: contractID, Kind: "dream", Goal: "把新的真实经历整理成可追溯的记忆、日记和内心片段",
		Inputs:         []string{fmt.Sprintf("after_change_seq=%d", request.SinceChangeSeq), fmt.Sprintf("until_change_seq=%d", highWatermark)},
		OutputArtifact: "memory projection + diary + whisper", DoneWhen: []string{"validated projection written or dry-run report produced"},
		RetryCap: 1, Status: store.WorkRunning, CorrelationID: corrID,
		Metadata: map[string]any{"dry_run": request.DryRun, "until_change_seq": highWatermark}, CreatedAt: now, UpdatedAt: now,
	}
	if err := r.events.WithTx(ctx, func(tx store.StoreTx) error { return tx.PutWorkContract(contract) }); err != nil {
		return DreamResult{}, err
	}
	result, runErr := r.runWithContract(ctx, request, contract, highWatermark)
	finished := r.clock.Now()
	contract.UpdatedAt = finished
	contract.CompletedAt = &finished
	if runErr != nil {
		contract.Status = store.WorkFailed
	} else {
		contract.Status = store.WorkSucceeded
	}
	result.Contract = contract
	receiptSeq := 1
	if receipts, err := r.events.WorkReceipts(ctx, contract.ID); err == nil {
		receiptSeq = len(receipts) + 1
	}
	receipt := store.ChangeReceipt{
		ID: fmt.Sprintf("receipt_%s_%d", contract.ID, receiptSeq), WorkUnitID: contract.ID, CorrelationID: corrID,
		ContextSources: result.InputEventIDs, ModelRoute: "dream", CostTokens: result.CostTokens,
		ArtifactRef: strings.Join(result.MemoryIDs, ","), Outcome: contract.Status,
		FailureReason: errorString(runErr), CreatedAt: finished,
		Verification: map[string]any{"evidence_refs_validated": true, "initiative_count": len(result.InitiativeIDs), "relationship_count": len(result.RelationshipIDs), "dry_run": request.DryRun, "until_change_seq": highWatermark},
	}
	if err := r.events.WithTx(ctx, func(tx store.StoreTx) error {
		if err := tx.PutWorkContract(contract); err != nil {
			return err
		}
		return tx.AppendWorkReceipt(receipt)
	}); err != nil {
		return result, err
	}
	result.Receipt = receipt
	return result, runErr
}

func (r *DreamRunner) runWithContract(ctx context.Context, request DreamRequest, contract store.WorkContract, until int64) (DreamResult, error) {
	events, err := r.events.CurrentEvents(ctx, store.EventQuery{
		PersonID: request.InstanceID, AfterChangeSeq: request.SinceChangeSeq,
		Roles: []string{"user", "assistant", "system"}, Kinds: []string{store.EventKindMessage, store.EventKindActivity},
		Limit: request.BatchLimit * 2, Ascending: true,
	})
	if err != nil {
		return DreamResult{}, err
	}
	batch := []store.SourceEvent{}
	for _, event := range events {
		if event.Kind == store.EventKindActivity {
			if terminal, _ := event.Payload["terminal"].(bool); !terminal {
				continue
			}
		}
		if event.ChangeSeq <= until {
			batch = append(batch, event)
		}
		if len(batch) >= request.BatchLimit {
			break
		}
	}
	// Dream must reason over life in trusted event-time order, not merely in
	// archive ingestion order. Unknown occurrence times keep their honesty and
	// fall back to record order only for deterministic transcript placement.
	sort.SliceStable(batch, func(i, j int) bool {
		left, right := batch[i], batch[j]
		lt, rt := left.OccurredAt, right.OccurredAt
		if lt.IsZero() {
			lt = left.RecordedAt
		}
		if rt.IsZero() {
			rt = right.RecordedAt
		}
		if !lt.Equal(rt) {
			return lt.Before(rt)
		}
		return left.ChangeSeq < right.ChangeSeq
	})
	result := DreamResult{UntilChangeSeq: until, DryRun: request.DryRun}
	for _, event := range batch {
		result.InputEventIDs = append(result.InputEventIDs, event.ID)
	}
	if len(batch) == 0 {
		return result, nil
	}
	output, cost, err := r.runDreamJobs(ctx, batch, contract.CorrelationID)
	if err != nil {
		return result, err
	}
	result.CostTokens = cost
	memories := validateDreamMemories(output, batch, contract.ID, r.clock.Now())
	result.MemoryIDs = memoryIDs(memories)
	if request.DryRun {
		return result, nil
	}
	projectionEvents := make([]store.SourceEvent, 0, len(memories))
	for _, record := range memories {
		projectionEvents = append(projectionEvents, memory.MemoryProjectionEvent(request.InstanceID, contract.ID, record, r.clock.Now()))
	}
	if len(projectionEvents) > 0 {
		// Projection artifacts are written to the append-only archive before the
		// mutable index so a crash can be repaired by replay instead of trusted
		// database state.
		if _, err := r.events.AppendEvents(ctx, projectionEvents...); err != nil {
			return result, err
		}
	}
	for _, record := range memories {
		if err := r.projections.PutMemory(ctx, record); err != nil {
			return result, err
		}
	}
	initiativeIDs, err := r.recordDreamInitiatives(ctx, output, batch, request.InstanceID)
	if err != nil {
		return result, err
	}
	result.InitiativeIDs = initiativeIDs
	relationshipIDs, err := r.recordDreamRelationships(ctx, output, batch, request.InstanceID)
	if err != nil {
		return result, err
	}
	result.RelationshipIDs = relationshipIDs
	diaryID, whisperID, err := r.appendDreamArtifacts(ctx, contract, output, until)
	if err != nil {
		return result, err
	}
	result.DiaryEventID = diaryID
	result.WhisperEventID = whisperID
	return result, nil
}

type dreamOutput struct {
	Memories []struct {
		Text           string   `json:"text"`
		SourceEventIDs []string `json:"source_event_ids"`
		Confidence     float64  `json:"confidence"`
		Uncertain      bool     `json:"uncertain"`
	} `json:"memories"`
	Initiatives []struct {
		Text           string   `json:"text"`
		SourceEventIDs []string `json:"source_event_ids"`
	} `json:"initiatives"`
	Relationships []struct {
		PersonID             string   `json:"person_id"`
		Tier                 string   `json:"tier"`
		Relationship         string   `json:"relationship"`
		Boundaries           string   `json:"boundaries"`
		Summary              string   `json:"summary"`
		SourceEventIDs       []string `json:"source_event_ids"`
		Certainty            string   `json:"certainty"`
		ConfirmationQuestion string   `json:"confirmation_question"`
	} `json:"relationships"`
	Diary   string `json:"diary"`
	Whisper string `json:"whisper"`
}

// runDreamJobs keeps consolidation, social/self reflection and first-person
// artifact writing as separate bounded jobs. They share one batch high-watermark
// and receipt, but no single prompt is allowed to own every kind of output.
func (r *DreamRunner) runDreamJobs(ctx context.Context, batch []store.SourceEvent, corrID string) (dreamOutput, int64, error) {
	var merged dreamOutput
	var cost int64
	jobs := []struct {
		name     string
		task     brain.PromptTaskID
		messages func([]store.SourceEvent, string) []brain.Message
		merge    func(dreamOutput)
	}{
		{name: "consolidator", task: brain.PromptTaskDreamMemory, messages: dreamMemoryMessages, merge: func(out dreamOutput) { merged.Memories = out.Memories }},
		{name: "reflection", task: brain.PromptTaskDreamReflection, messages: dreamReflectionMessages, merge: func(out dreamOutput) { merged.Initiatives = out.Initiatives; merged.Relationships = out.Relationships }},
		{name: "artifacts", task: brain.PromptTaskDreamArtifact, messages: dreamArtifactMessages, merge: func(out dreamOutput) { merged.Diary = out.Diary; merged.Whisper = out.Whisper }},
	}
	for _, job := range jobs {
		composed, err := brain.NewPromptComposer().Compose(job.task, nil)
		if err != nil {
			return dreamOutput{}, cost, fmt.Errorf("compose dream %s prompt: %w", job.name, err)
		}
		response, err := r.model.Chat(ctx, brain.ChatRequest{
			Route: "dream", Messages: job.messages(batch, composed.System),
			Metadata: map[string]string{
				"phase": "dream", "job": job.name, "correlation_id": corrID,
				"prompt_task_id": string(composed.TaskID), "prompt_version": composed.Version,
				"prompt_hash": composed.Hash, "prompt_modules": strings.Join(brain.PromptModuleIDs(composed.Modules), ","),
			},
		})
		if err != nil {
			return dreamOutput{}, cost, err
		}
		cost += response.Usage.TotalTokens
		output, err := parseDreamOutputForJob(response.Message.Content, job.name)
		if err != nil {
			return dreamOutput{}, cost, fmt.Errorf("dream %s output: %w", job.name, err)
		}
		job.merge(output)
	}
	return merged, cost, nil
}

func dreamTimeText(at time.Time) string {
	if at.IsZero() {
		return "unknown"
	}
	return at.UTC().Format("2006-01-02 15:04:05 UTC")
}

func writeDreamTranscriptEvent(transcript *strings.Builder, event store.SourceEvent) {
	precision := event.TimePrecision
	if precision == "" {
		precision = store.PrecisionUnknown
	}
	fmt.Fprintf(transcript, "[%s] occurred=%s recorded=%s precision=%s kind=%s role=%s speaker=%s: %s\n",
		event.ID, dreamTimeText(event.OccurredAt), dreamTimeText(event.RecordedAt), precision, event.Kind, event.Role, dreamSpeakerLabel(event), event.Content)
}

func dreamMemoryMessages(events []store.SourceEvent, system string) []brain.Message {
	var transcript strings.Builder
	for _, event := range events {
		writeDreamTranscriptEvent(&transcript, event)
	}
	return []brain.Message{
		{Role: brain.RoleSystem, Content: system},
		{Role: brain.RoleUser, Content: transcript.String()},
	}
}

func dreamReflectionMessages(events []store.SourceEvent, system string) []brain.Message {
	var transcript strings.Builder
	for _, event := range events {
		writeDreamTranscriptEvent(&transcript, event)
	}
	return []brain.Message{
		{Role: brain.RoleSystem, Content: system},
		{Role: brain.RoleUser, Content: transcript.String()},
	}
}

func dreamArtifactMessages(events []store.SourceEvent, system string) []brain.Message {
	var transcript strings.Builder
	for _, event := range events {
		writeDreamTranscriptEvent(&transcript, event)
	}
	return []brain.Message{
		{Role: brain.RoleSystem, Content: system},
		{Role: brain.RoleUser, Content: transcript.String()},
	}
}

func (r *DreamRunner) recordDreamRelationships(ctx context.Context, output dreamOutput, batch []store.SourceEvent, instanceID string) ([]string, error) {
	if r.assessor == nil || len(output.Relationships) == 0 {
		return nil, nil
	}
	valid := map[string]bool{}
	for _, event := range batch {
		valid[event.ID] = true
	}
	ids := []string{}
	for _, candidate := range output.Relationships {
		refs := []string{}
		for _, ref := range candidate.SourceEventIDs {
			if valid[ref] {
				refs = append(refs, ref)
			}
		}
		if len(refs) == 0 || strings.TrimSpace(candidate.PersonID) == "" || strings.TrimSpace(candidate.Summary) == "" {
			continue
		}
		assessment, err := r.assessor.Assess(ctx, DreamRelationshipInput{
			InstanceID: instanceID, PersonID: candidate.PersonID, Tier: candidate.Tier, Relationship: candidate.Relationship,
			Boundaries: candidate.Boundaries, Summary: candidate.Summary, SourceEventIDs: refs, Certainty: candidate.Certainty,
			ConfirmationQuestion: candidate.ConfirmationQuestion, CreatedBy: "dream",
		})
		if err != nil {
			return nil, err
		}
		ids = append(ids, assessment.ID)
	}
	return ids, nil
}

func dreamSpeakerLabel(event store.SourceEvent) string {
	switch event.Role {
	case "assistant":
		return "ME"
	case "user":
		if strings.TrimSpace(event.ActorID) != "" {
			return "THEM(" + event.ActorID + ")"
		}
		return "THEM"
	case "system":
		return "SYSTEM"
	default:
		return strings.ToUpper(event.Role)
	}
}

func parseDreamOutput(raw string) (dreamOutput, error) {
	return parseDreamOutputForJob(raw, "")
}

// parseDreamOutputForJob keeps each dream job strict about the fields it owns
// without letting unused placeholder fields poison the whole batch. Models
// often fill the unused arrays in the shared example with strings when writing
// diary artifacts; those arrays are not evidence for this job and must not
// destroy an otherwise valid diary. The fields a job does own remain strictly
// typed because memory, initiative and relationship claims require evidence.
func parseDreamOutputForJob(raw string, job string) (dreamOutput, error) {
	raw = strings.TrimSpace(strings.TrimPrefix(strings.TrimSuffix(strings.TrimSpace(raw), "```"), "```json"))
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start < 0 || end <= start {
		return dreamOutput{}, fmt.Errorf("dream output is not JSON")
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw[start:end+1]), &envelope); err != nil {
		return dreamOutput{}, fmt.Errorf("dream output JSON: %w", err)
	}
	var output dreamOutput
	decode := func(key string, target any) error {
		rawField, ok := envelope[key]
		if !ok || string(rawField) == "null" {
			return nil
		}
		if err := json.Unmarshal(rawField, target); err != nil {
			return fmt.Errorf("dream output field %s: %w", key, err)
		}
		return nil
	}
	var err error
	switch job {
	case "consolidator":
		err = decode("memories", &output.Memories)
	case "reflection":
		if err = decode("initiatives", &output.Initiatives); err == nil {
			err = decode("relationships", &output.Relationships)
		}
	case "artifacts":
		if err = decode("diary", &output.Diary); err == nil {
			err = decode("whisper", &output.Whisper)
		}
	default:
		// Tests and lower-level callers still use the whole strict shape.
		if err = decode("memories", &output.Memories); err == nil {
			if err = decode("initiatives", &output.Initiatives); err == nil {
				if err = decode("relationships", &output.Relationships); err == nil {
					if err = decode("diary", &output.Diary); err == nil {
						err = decode("whisper", &output.Whisper)
					}
				}
			}
		}
	}
	if err != nil {
		return dreamOutput{}, err
	}
	return output, nil
}

func validateDreamMemories(output dreamOutput, batch []store.SourceEvent, contractID string, now time.Time) []memory.MemoryRecord {
	byID := map[string]store.SourceEvent{}
	for _, event := range batch {
		byID[event.ID] = event
	}
	out := []memory.MemoryRecord{}
	seen := map[string]bool{}
	for _, candidate := range output.Memories {
		text := strings.TrimSpace(candidate.Text)
		refs := uniqueStrings(candidate.SourceEventIDs)
		if text == "" || len(refs) == 0 || seen[text] {
			continue
		}
		evidence := []store.SourceEvent{}
		valid := true
		for _, id := range refs {
			event, ok := byID[id]
			if !ok {
				valid = false
				break
			}
			evidence = append(evidence, event)
		}
		if !valid {
			continue
		}
		scope, people, conversation := deriveDreamAudience(evidence)
		confidence := candidate.Confidence
		if confidence < 0 || confidence > 1 {
			confidence = 0.5
		}
		id := dreamMemoryID(contractID, text, refs)
		out = append(out, memory.MemoryRecord{
			ID: id, InstanceID: evidence[0].PersonID, Text: text, Kind: "semantic",
			AudienceScope: scope, AudiencePeopleIDs: people, AudienceConversationID: conversation,
			SourceEventIDs: refs, SourceHash: memory.HashSources(evidence), Confidence: confidence,
			Uncertain: candidate.Uncertain, Lifecycle: memory.MemoryActive, CreatedAt: now, UpdatedAt: now,
		})
		seen[text] = true
	}
	return out
}

func deriveDreamAudience(events []store.SourceEvent) (string, []string, string) {
	if len(events) == 0 {
		return store.AudienceAgentPrivate, nil, ""
	}
	scope := events[0].AudienceScope
	peopleKey := strings.Join(sortedCopy(events[0].AudiencePeopleIDs), "|")
	conversation := events[0].ConversationID
	for _, event := range events[1:] {
		if event.AudienceScope != scope || strings.Join(sortedCopy(event.AudiencePeopleIDs), "|") != peopleKey || event.ConversationID != conversation {
			return store.AudienceAgentPrivate, nil, ""
		}
	}
	if scope == store.AudienceDyadPrivate {
		return scope, sortedCopy(events[0].AudiencePeopleIDs), ""
	}
	if scope == store.AudienceGroupShared {
		return scope, nil, conversation
	}
	if scope == store.AudienceAgentPublic {
		return scope, nil, ""
	}
	return store.AudienceAgentPrivate, nil, ""
}

func (r *DreamRunner) recordDreamInitiatives(ctx context.Context, output dreamOutput, batch []store.SourceEvent, instanceID string) ([]string, error) {
	if r.persona == nil || len(output.Initiatives) == 0 {
		return nil, nil
	}
	byID := map[string]store.SourceEvent{}
	for _, event := range batch {
		byID[event.ID] = event
	}
	existingGoals, err := r.persona.Goals(ctx, persona.GoalQuery{InstanceID: instanceID, Limit: 200})
	if err != nil {
		return nil, err
	}
	existingByID := map[string]persona.Goal{}
	existingByText := map[string]persona.Goal{}
	for _, goal := range existingGoals {
		existingByID[goal.ID] = goal
		existingByText[strings.TrimSpace(goal.Text)] = goal
	}
	now := r.clock.Now()
	created := []string{}
	seenText := map[string]bool{}
	for _, candidate := range output.Initiatives {
		text := persona.NormalizeSelfInitiativeText(candidate.Text)
		refs := uniqueStrings(candidate.SourceEventIDs)
		if text == "" || len(refs) == 0 || seenText[text] {
			continue
		}
		valid := true
		for _, ref := range refs {
			if _, ok := byID[ref]; !ok {
				valid = false
				break
			}
		}
		if !valid {
			continue
		}
		id := persona.SelfInitiativeGoalID(strings.Join(refs, ","), text)
		// Exact-ID replay is idempotent. Semantic-text dedupe also prevents a
		// cancelled or completed project from being resurrected merely because a
		// later dream cites another supporting event for the same desire.
		if _, found := existingByID[id]; found {
			continue
		}
		if _, found := existingByText[text]; found {
			continue
		}
		kind := "self_project"
		targetPersonID := ""
		if persona.IsSocialOutreachText(text) {
			if source, ok := byID[refs[0]]; ok {
				targetPersonID = strings.TrimSpace(source.PeerID)
				if targetPersonID == "" && source.ActorID != "" && source.ActorID != "littly" {
					targetPersonID = source.ActorID
				}
				if targetPersonID != "" {
					kind = "social_outreach"
				}
			}
		}
		goal := persona.Goal{
			ID: id, InstanceID: instanceID, Text: text, Kind: kind, Status: persona.GoalOpen,
			SourceEventID: refs[0], TargetPersonID: targetPersonID, CreatedAt: now, UpdatedAt: now,
		}
		if err := r.persona.PutGoal(ctx, goal); err != nil {
			return nil, err
		}
		existingByID[id] = goal
		existingByText[text] = goal
		seenText[text] = true
		created = append(created, id)
	}
	return created, nil
}

func (r *DreamRunner) appendDreamArtifacts(ctx context.Context, contract store.WorkContract, output dreamOutput, until int64) (string, string, error) {
	now := r.clock.Now()
	diaryID, whisperID := "", ""
	events := []store.SourceEvent{}
	if text := strings.TrimSpace(output.Diary); text != "" {
		diaryID = contract.ID + "_diary"
		events = append(events, dreamArtifactEvent(diaryID, contract, store.EventKindDiary, text, now, until))
	}
	if text := strings.TrimSpace(output.Whisper); text != "" {
		whisperID = contract.ID + "_whisper"
		events = append(events, dreamArtifactEvent(whisperID, contract, store.EventKindWhisper, text, now, until))
	}
	if len(events) == 0 {
		return "", "", nil
	}
	pending := []store.SourceEvent{}
	for _, event := range events {
		existing, found, err := r.events.CurrentEvent(ctx, event.ID)
		if err != nil {
			return "", "", err
		}
		if found {
			if existing.LifecycleStatus == "" && existing.Kind == event.Kind && existing.Content == event.Content {
				// A retry after a crash between projection and receipt writes is a
				// replay of the same deterministic artifact, not a new observation.
				continue
			}
			return "", "", fmt.Errorf("dream artifact %q already exists with different content", event.ID)
		}
		pending = append(pending, event)
	}
	if len(pending) > 0 {
		if _, err := r.events.AppendEvents(ctx, pending...); err != nil {
			return "", "", err
		}
	}
	return diaryID, whisperID, nil
}

func dreamArtifactEvent(id string, contract store.WorkContract, kind, content string, now time.Time, until int64) store.SourceEvent {
	return store.SourceEvent{
		ID: id, PersonID: "littly", ConversationID: "internal", ConversationType: "internal",
		ActorID: "littly", AudienceScope: store.AudienceAgentPrivate, Role: "assistant", Kind: kind,
		Content: content, Payload: map[string]any{"work_unit": contract.ID, "until_change_seq": until},
		OccurredAt: now, RecordedAt: now, CorrelationID: contract.CorrelationID,
	}
}

func dreamMemoryID(contractID, text string, refs []string) string {
	sum := sha256.Sum256([]byte(contractID + "\x00" + text + "\x00" + strings.Join(refs, ",")))
	return fmt.Sprintf("mem_%x", sum[:12])
}

func memoryIDs(records []memory.MemoryRecord) []string {
	out := make([]string, 0, len(records))
	for _, record := range records {
		out = append(out, record.ID)
	}
	return out
}

func uniqueStrings(input []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, item := range input {
		item = strings.TrimSpace(item)
		if item != "" && !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	sort.Strings(out)
	return out
}

func sortedCopy(input []string) []string {
	out := append([]string(nil), input...)
	sort.Strings(out)
	return out
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
