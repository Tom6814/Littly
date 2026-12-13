package life

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/felinics/memoh/internal/littly/brain"
	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/persona"
	"github.com/felinics/memoh/internal/littly/store"
)

type GrowthRequest struct {
	InstanceID string
	Limit      int
	ContractID string
}

type GrowthResult struct {
	Contract store.WorkContract
	Receipt  store.ChangeReceipt
	Proposal persona.GrowthProposal
	Applied  bool
}

// GrowthRunner produces evidence-bound self-growth and activates it when a
// SelfService is present. Validation is mechanical; becoming herself is not
// owner-permissioned.
type GrowthRunner struct {
	events  store.EventStore
	persona persona.Store
	self    *persona.SelfService
	model   brain.ChatModel
	clock   kernel.Clock
}

func NewGrowthRunner(events store.EventStore, personaStore persona.Store, model brain.ChatModel, clock kernel.Clock) *GrowthRunner {
	if events == nil || personaStore == nil || model == nil || clock == nil {
		panic("life: growth runner requires event store, persona store, model and clock")
	}
	return &GrowthRunner{events: events, persona: personaStore, model: model, clock: clock}
}

func (r *GrowthRunner) SetSelfService(self *persona.SelfService) {
	r.self = self
}

func (r *GrowthRunner) Run(ctx context.Context, request GrowthRequest) (GrowthResult, error) {
	if request.InstanceID == "" {
		request.InstanceID = "littly"
	}
	if request.Limit <= 0 {
		request.Limit = 80
	}
	ctx, corrID := kernel.EnsureCorrelationID(ctx)
	highWatermark, err := r.events.LatestChangeSeq(ctx)
	if err != nil {
		return GrowthResult{}, err
	}
	contractID := request.ContractID
	if contractID == "" {
		contractID = fmt.Sprintf("growth_%s_%d", request.InstanceID, highWatermark)
	}
	if existing, found, err := r.events.WorkContract(ctx, contractID); err != nil {
		return GrowthResult{}, err
	} else if found && existing.Status == store.WorkSucceeded {
		proposal, found, err := r.persona.GrowthProposal(ctx, contractID+"_proposal")
		if err != nil {
			return GrowthResult{}, err
		}
		if found {
			result := GrowthResult{Contract: existing, Proposal: proposal}
			if receipts, err := r.events.WorkReceipts(ctx, contractID); err == nil && len(receipts) > 0 {
				result.Receipt = receipts[len(receipts)-1]
			}
			return result, nil
		}
	}
	now := r.clock.Now()
	contract := store.WorkContract{
		ID: contractID, Kind: "growth_shadow", Goal: "从近期真实经历中形成一份可审计的自我成长修订",
		OutputArtifact: "evidence-bound growth revision", RetryCap: 0, Status: store.WorkRunning,
		CorrelationID: corrID, Metadata: map[string]any{"until_change_seq": highWatermark}, CreatedAt: now, UpdatedAt: now,
		DoneWhen: []string{"validated growth revision stored and activated, or validation failed"},
	}
	if err := r.events.WithTx(ctx, func(tx store.StoreTx) error { return tx.PutWorkContract(contract) }); err != nil {
		return GrowthResult{}, err
	}
	result, runErr := r.run(ctx, request, contract)
	finished := r.clock.Now()
	contract.CompletedAt = &finished
	contract.UpdatedAt = finished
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
		ContextSources: result.Proposal.EvidenceEventIDs, ModelRoute: "growth_shadow",
		CostTokens: result.Receipt.CostTokens, ArtifactRef: result.Proposal.ID,
		Outcome: contract.Status, FailureReason: errorString(runErr), CreatedAt: finished,
		Verification: map[string]any{"evidence_refs_validated": true, "automatic_activation": result.Applied},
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

type growthOutput struct {
	Summary          string   `json:"summary"`
	PublicSelfDraft  string   `json:"public_self_draft"`
	PrivateNotes     string   `json:"private_notes"`
	EvidenceEventIDs []string `json:"evidence_event_ids"`
}

func (r *GrowthRunner) run(ctx context.Context, request GrowthRequest, contract store.WorkContract) (GrowthResult, error) {
	events, err := r.events.CurrentEvents(ctx, store.EventQuery{
		PersonID: request.InstanceID, Limit: request.Limit, Ascending: false,
		Kinds: []string{store.EventKindMessage, store.EventKindDiary, store.EventKindWhisper, store.EventKindActivity},
	})
	if err != nil {
		return GrowthResult{}, err
	}
	if len(events) == 0 {
		return GrowthResult{}, fmt.Errorf("growth has no evidence events")
	}
	for i, j := 0, len(events)-1; i < j; i, j = i+1, j-1 {
		events[i], events[j] = events[j], events[i]
	}
	selfState, selfFound, selfErr := r.persona.Self(ctx, request.InstanceID)
	if selfErr != nil {
		return GrowthResult{}, selfErr
	}
	if !selfFound {
		selfState = persona.SelfState{}
	}
	response, err := r.model.Chat(ctx, brain.ChatRequest{
		Route: "growth_shadow", Messages: growthMessages(events, selfState),
		Metadata: map[string]string{"phase": "growth_shadow", "correlation_id": contract.CorrelationID},
	})
	if err != nil {
		return GrowthResult{}, err
	}
	var output growthOutput
	if err := json.Unmarshal([]byte(extractJSONObject(response.Message.Content)), &output); err != nil {
		return GrowthResult{}, fmt.Errorf("growth output JSON: %w", err)
	}
	validIDs := map[string]bool{}
	for _, event := range events {
		validIDs[event.ID] = true
	}
	evidence := []string{}
	for _, id := range output.EvidenceEventIDs {
		if validIDs[id] {
			evidence = appendIfMissing(evidence, id)
		}
	}
	if len(evidence) == 0 {
		return GrowthResult{}, fmt.Errorf("growth proposal has no valid evidence refs")
	}
	proposal := persona.GrowthProposal{
		ID: contract.ID + "_proposal", InstanceID: request.InstanceID,
		Summary: strings.TrimSpace(output.Summary), PublicSelfDraft: strings.TrimSpace(output.PublicSelfDraft),
		PrivateNotes: strings.TrimSpace(output.PrivateNotes), EvidenceEventIDs: evidence,
		Status: persona.GrowthShadow, CreatedAt: r.clock.Now(),
	}
	if echoesPrivateEvidence(proposal.PublicSelfDraft, events) {
		return GrowthResult{}, fmt.Errorf("growth public self draft echoes private evidence")
	}
	if err := persona.ValidateGrowthProposal(proposal); err != nil {
		return GrowthResult{}, err
	}
	if err := r.persona.PutGrowthProposal(ctx, proposal); err != nil {
		return GrowthResult{}, err
	}
	result := GrowthResult{Proposal: proposal, Receipt: store.ChangeReceipt{CostTokens: response.Usage.TotalTokens}}
	if r.self != nil {
		if _, err := r.self.ApplyGrowthProposal(ctx, proposal.ID); err != nil {
			return GrowthResult{}, fmt.Errorf("activate validated growth proposal: %w", err)
		}
		proposal.Status = persona.GrowthApplied
		result.Proposal = proposal
		result.Applied = true
	}
	return result, nil
}

// echoesPrivateEvidence is a deliberately conservative mechanical privacy
// gate. Growth may reason over private material, but the public self must be
// an abstraction of it, not a portable quote. Sixteen contiguous runes are
// long enough to catch copied confidences without banning ordinary values
// language. This is a backstop, not a claim that language privacy is solved.
func echoesPrivateEvidence(draft string, events []store.SourceEvent) bool {
	draftRunes := []rune(strings.Join(strings.Fields(draft), ""))
	if len(draftRunes) < 16 {
		return false
	}
	for _, event := range events {
		if event.AudienceScope == store.AudienceAgentPublic {
			continue
		}
		source := strings.Join(strings.Fields(event.Content), "")
		if source == "" {
			continue
		}
		for start := 0; start+16 <= len(draftRunes); start++ {
			if strings.Contains(source, string(draftRunes[start:start+16])) {
				return true
			}
		}
	}
	return false
}

func growthMessages(events []store.SourceEvent, selfState persona.SelfState) []brain.Message {
	var transcript strings.Builder
	selfUpdated := ""
	if !selfState.UpdatedAt.IsZero() {
		selfUpdated = selfState.UpdatedAt.UTC().Format("2006-01-02 15:04:05 UTC")
	}
	for _, event := range events {
		marker := ""
		if !selfState.UpdatedAt.IsZero() && event.OccurredAt.After(selfState.UpdatedAt) {
			marker = " [可能已受当前自我理解影响，不能当作完全独立证据]"
		}
		fmt.Fprintf(&transcript, "[%s] %s %s/%s %s: %s%s\n", event.ID, event.OccurredAt.UTC().Format("2006-01-02 15:04"), event.Kind, event.Role, dreamSpeakerLabel(event), event.Content, marker)
	}
	var selfText strings.Builder
	if strings.TrimSpace(selfState.PublicAddendum) != "" || strings.TrimSpace(selfState.PrivateSelf) != "" {
		fmt.Fprintf(&selfText, "当前自我理解（版本 %d，更新于 %s）：\n公开层：%s\n内部层：%s\n\n", selfState.Version, selfUpdated, selfState.PublicAddendum, selfState.PrivateSelf)
	}
	return []brain.Message{
		{Role: brain.RoleSystem, Content: "你在帮助一个连续存在的数字人回望自己的生活，准备一份影子成长观察。你不是另一个人格，也不是在给她下达行为指令。只输出 JSON：{\"summary\":\"...\",\"public_self_draft\":\"可以公开呈现的自我理解\",\"private_notes\":\"内部观察\",\"evidence_event_ids\":[\"...\"]}。必须引用真实 event id；公开草稿不能泄露任何私人关系细节；这会经过证据和隐私校验。自我理解是描述性的，不是命令她以后必须怎样表现；短期情绪、单次事件和已经被当前自我理解影响过的行为，都不能直接证明稳定人格或价值观改变。"},
		{Role: brain.RoleUser, Content: selfText.String() + transcript.String()},
	}
}

func extractJSONObject(raw string) string {
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start < 0 || end <= start {
		return raw
	}
	return raw[start : end+1]
}

func appendIfMissing(items []string, item string) []string {
	for _, existing := range items {
		if existing == item {
			return items
		}
	}
	return append(items, item)
}
