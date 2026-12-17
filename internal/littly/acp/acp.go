// Package acp is the machine-enforced delegation harness for long-running
// coding/research work. Autonomy decides that she wants a thing done; this
// package decides what may execute, how many attempts exist, and what evidence
// must be left behind.
package acp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/store"
)

type RiskTier string

const (
	RiskSandbox    RiskTier = "sandbox"
	RiskNetwork    RiskTier = "network"
	RiskPublish    RiskTier = "publish"
	RiskCredential RiskTier = "credential"
	RiskDelete     RiskTier = "delete"
)

type Action struct {
	Kind       string            `json:"kind"`
	Target     string            `json:"target"`
	Parameters map[string]string `json:"parameters,omitempty"`
}

type StepResult struct {
	ArtifactRef string `json:"artifact_ref,omitempty"`
	Evidence    string `json:"evidence,omitempty"`
	Tokens      int64  `json:"tokens,omitempty"`
	Rollback    string `json:"rollback,omitempty"`
	Done        bool   `json:"done,omitempty"`
}

type Executor interface {
	ExecuteStep(ctx context.Context, contract store.WorkContract, action Action) (StepResult, error)
}

type TaskRequest struct {
	InstanceID     string
	Goal           string
	Inputs         []string
	OutputArtifact string
	Constraints    []string
	DoneWhen       []string
	BudgetTokens   int64
	MaxSteps       int
	Risk           RiskTier
	Approved       bool
	IdempotencyKey string
	// Origin records who initiated the desire. ACP is primarily her way of
	// acting on self-chosen projects; a person may suggest work, but approval
	// is only a safety gate and does not make that person the task owner.
	Origin            string
	InitiatorPersonID string
	SourceGoalID      string
	SourceEventID     string
}

func ValidateTaskRequest(request TaskRequest) error {
	if strings.TrimSpace(request.InstanceID) == "" || strings.TrimSpace(request.Goal) == "" {
		return fmt.Errorf("acp instance id and goal are required")
	}
	if len(request.DoneWhen) == 0 {
		return fmt.Errorf("acp done_when is required")
	}
	if strings.TrimSpace(request.OutputArtifact) == "" {
		return fmt.Errorf("acp output artifact is required")
	}
	if request.BudgetTokens <= 0 {
		return fmt.Errorf("acp token budget must be positive")
	}
	if request.MaxSteps <= 0 || request.MaxSteps > 100 {
		return fmt.Errorf("acp max steps must be in 1..100")
	}
	switch request.Risk {
	case RiskSandbox, RiskNetwork, RiskPublish, RiskCredential, RiskDelete:
	default:
		return fmt.Errorf("acp risk tier %q is invalid", request.Risk)
	}
	return nil
}

func RequiresApproval(risk RiskTier) bool {
	// Risk is recorded for audit, cost and tool selection; it is not a request
	// for owner permission. The environment already bounds what can execute.
	return false
}

func contractID(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "acp_" + hex.EncodeToString(sum[:])[:24]
}

type Coordinator struct {
	events   store.EventStore
	executor Executor
	clock    kernel.Clock
}

func NewCoordinator(events store.EventStore, executor Executor, clock kernel.Clock) *Coordinator {
	if events == nil || executor == nil || clock == nil {
		panic("acp: events, executor and clock are required")
	}
	return &Coordinator{events: events, executor: executor, clock: clock}
}

// Submit creates or returns an idempotently existing bounded work contract.
// Repeating the same request does not consume another task slot.
func (c *Coordinator) Submit(ctx context.Context, request TaskRequest) (store.WorkContract, error) {
	if err := ValidateTaskRequest(request); err != nil {
		return store.WorkContract{}, err
	}
	key := strings.TrimSpace(request.IdempotencyKey)
	if key == "" {
		key = request.InstanceID + "\x00" + request.Goal + "\x00" + strings.Join(request.Inputs, "\x00")
	}
	id := contractID(key)
	if existing, found, err := c.events.WorkContract(ctx, id); err != nil {
		return store.WorkContract{}, err
	} else if found {
		return existing, nil
	}
	ctx, corrID := kernel.EnsureCorrelationID(ctx)
	now := c.clock.Now()
	contract := store.WorkContract{
		ID: id, Kind: "acp_task", Goal: request.Goal, Inputs: append([]string{}, request.Inputs...),
		OutputArtifact: request.OutputArtifact, Constraints: append([]string{}, request.Constraints...),
		DoneWhen: append([]string{}, request.DoneWhen...), BudgetTokens: request.BudgetTokens,
		RetryCap: request.MaxSteps - 1, Escalation: "safety_review", Status: store.WorkPending,
		CorrelationID: corrID, CreatedAt: now, UpdatedAt: now,
		Metadata: map[string]any{
			"instance_id": request.InstanceID, "risk": string(request.Risk),
			"requires_approval": RequiresApproval(request.Risk), "approved": request.Approved || !RequiresApproval(request.Risk),
			"origin": taskOrigin(request), "initiator_person_id": request.InitiatorPersonID,
			"source_goal_id": request.SourceGoalID, "source_event_id": request.SourceEventID,
			"steps": 0, "tokens_used": int64(0),
		},
	}
	err := c.events.WithTx(ctx, func(tx store.StoreTx) error { return tx.PutWorkContract(contract) })
	return contract, err
}

func taskOrigin(request TaskRequest) string {
	origin := strings.TrimSpace(request.Origin)
	if origin == "" {
		return "human_suggestion"
	}
	return origin
}

func (c *Coordinator) Approve(ctx context.Context, taskID string) (store.WorkContract, error) {
	contract, found, err := c.events.WorkContract(ctx, taskID)
	if err != nil {
		return store.WorkContract{}, err
	}
	if !found {
		return store.WorkContract{}, fmt.Errorf("acp task %q not found", taskID)
	}
	if contract.Metadata == nil {
		contract.Metadata = map[string]any{}
	}
	contract.Metadata["approved"] = true
	contract.UpdatedAt = c.clock.Now()
	err = c.events.WithTx(ctx, func(tx store.StoreTx) error { return tx.PutWorkContract(contract) })
	return contract, err
}

// FailIfExhausted closes a non-terminal contract before a caller spends more
// model or executor cost on it. It returns a non-empty reason only when the
// contract is terminal or has just been failed by the step/token ledger.
func (c *Coordinator) FailIfExhausted(ctx context.Context, taskID string) (store.WorkContract, string, error) {
	contract, found, err := c.events.WorkContract(ctx, taskID)
	if err != nil {
		return store.WorkContract{}, "", err
	}
	if !found {
		return store.WorkContract{}, "", fmt.Errorf("acp task %q not found", taskID)
	}
	if contract.Status == store.WorkSucceeded || contract.Status == store.WorkFailed {
		return contract, "terminal", nil
	}
	steps := metadataInt(contract.Metadata, "steps")
	if steps > contract.RetryCap {
		contract.Status = store.WorkFailed
		contract.Escalation = "safety_review"
		if err := c.finish(ctx, contract, StepResult{}, "step cap exceeded", nil); err != nil {
			return contract, "", err
		}
		return contract, "step cap exceeded", nil
	}
	tokens := metadataInt64(contract.Metadata, "tokens_used")
	if tokens >= contract.BudgetTokens {
		contract.Status = store.WorkFailed
		if err := c.finish(ctx, contract, StepResult{}, "token budget exhausted", nil); err != nil {
			return contract, "", err
		}
		return contract, "token budget exhausted", nil
	}
	return contract, "", nil
}

// Step executes exactly one bounded step. It never loops hidden inside the
// model: step count, retries, budget and escalation are ledger facts.
func (c *Coordinator) Step(ctx context.Context, taskID string, action Action) (store.WorkContract, StepResult, error) {
	contract, found, err := c.events.WorkContract(ctx, taskID)
	if err != nil {
		return store.WorkContract{}, StepResult{}, err
	}
	if !found {
		return store.WorkContract{}, StepResult{}, fmt.Errorf("acp task %q not found", taskID)
	}
	if contract.Status == store.WorkSucceeded || contract.Status == store.WorkFailed {
		return contract, StepResult{}, fmt.Errorf("acp task %q is terminal with status %q", taskID, contract.Status)
	}
	if metadataBool(contract.Metadata, "requires_approval") && !metadataBool(contract.Metadata, "approved") {
		return contract, StepResult{}, fmt.Errorf("acp task %q requires safety approval", taskID)
	}
	steps := metadataInt(contract.Metadata, "steps")
	if steps > contract.RetryCap {
		contract.Status = store.WorkFailed
		contract.Escalation = "safety_review"
		if finishErr := c.finish(ctx, contract, StepResult{}, "step cap exceeded", nil); finishErr != nil {
			return contract, StepResult{}, finishErr
		}
		return contract, StepResult{}, fmt.Errorf("acp task %q step cap exceeded", taskID)
	}
	tokens := metadataInt64(contract.Metadata, "tokens_used")
	if tokens >= contract.BudgetTokens {
		contract.Status = store.WorkFailed
		if finishErr := c.finish(ctx, contract, StepResult{}, "token budget exhausted", nil); finishErr != nil {
			return contract, StepResult{}, finishErr
		}
		return contract, StepResult{}, fmt.Errorf("acp task %q token budget exhausted", taskID)
	}
	if strings.TrimSpace(action.Kind) == "" {
		return contract, StepResult{}, fmt.Errorf("acp action kind is required")
	}
	if contract.Metadata == nil {
		contract.Metadata = map[string]any{}
	}
	contract.Metadata["steps"] = steps + 1
	contract.Status = store.WorkRunning
	contract.UpdatedAt = c.clock.Now()
	var result StepResult
	var execErr error
	if action.Kind == "planner_error" {
		result = StepResult{Evidence: strings.TrimSpace(action.Parameters["evidence"])}
		if result.Evidence == "" {
			result.Evidence = "planner chose an invalid action"
		}
	} else {
		result, execErr = c.executor.ExecuteStep(ctx, contract, action)
	}
	if raw := strings.TrimSpace(action.Parameters["planner_tokens"]); raw != "" {
		if plannerTokens, parseErr := strconv.ParseInt(raw, 10, 64); parseErr == nil && plannerTokens > 0 {
			result.Tokens += plannerTokens
		}
	}
	appendStepObservation(contract.Metadata, action, result, execErr)
	now := c.clock.Now()
	contract.UpdatedAt = now
	contract.Metadata["tokens_used"] = metadataInt64(contract.Metadata, "tokens_used") + result.Tokens
	if result.Tokens > 0 {
		contract.Retries = steps // completed attempts after the first are retries by definition
	}
	if execErr != nil {
		contract.Status = store.WorkFailed
		if finishErr := c.finish(ctx, contract, result, execErr.Error(), []string{"executor_error"}); finishErr != nil {
			return contract, result, finishErr
		}
		return contract, result, execErr
	}
	if metadataInt64(contract.Metadata, "tokens_used") > contract.BudgetTokens {
		contract.Status = store.WorkFailed
		if finishErr := c.finish(ctx, contract, result, "token budget exceeded", []string{"budget_gate"}); finishErr != nil {
			return contract, result, finishErr
		}
		return contract, result, fmt.Errorf("acp task %q token budget exceeded", taskID)
	}
	if result.Done {
		if strings.TrimSpace(result.ArtifactRef) == "" {
			contract.Status = store.WorkFailed
			if finishErr := c.finish(ctx, contract, result, "done step did not produce the contracted artifact", []string{"artifact_required"}); finishErr != nil {
				return contract, result, finishErr
			}
			return contract, result, fmt.Errorf("acp task %q missing artifact", taskID)
		}
		contract.Status = store.WorkSucceeded
		finished := now
		contract.CompletedAt = &finished
		if finishErr := c.finish(ctx, contract, result, "", []string{"artifact_present", "done_when_declared"}); finishErr != nil {
			return contract, result, finishErr
		}
		return contract, result, nil
	}
	contract.Status = store.WorkRunning
	if err := c.events.WithTx(ctx, func(tx store.StoreTx) error {
		if err := tx.PutWorkContract(contract); err != nil {
			return err
		}
		_, err := tx.AppendEvents(acpActivityEvent(contract, result, "", false))
		return err
	}); err != nil {
		return contract, result, err
	}
	return contract, result, nil
}

func appendStepObservation(metadata map[string]any, action Action, result StepResult, execErr error) {
	if metadata == nil {
		return
	}
	evidence := result.Evidence
	if execErr != nil {
		if evidence != "" {
			evidence += "; "
		}
		evidence += execErr.Error()
	}
	record := map[string]any{
		"action": action.Kind, "target": action.Target, "artifact_ref": result.ArtifactRef,
		"done": result.Done, "evidence": compactAuditText(evidence, 500),
	}
	log, _ := metadata["steps_log"].([]map[string]any)
	if raw, ok := metadata["steps_log"].([]any); ok {
		log = nil
		for _, item := range raw {
			if typed, ok := item.(map[string]any); ok {
				log = append(log, typed)
			}
		}
	}
	log = append(log, record)
	if len(log) > 6 {
		log = append([]map[string]any{}, log[len(log)-6:]...)
	}
	metadata["steps_log"] = log
}

func (c *Coordinator) finish(ctx context.Context, contract store.WorkContract, result StepResult, failure string, verification []string) error {
	now := c.clock.Now()
	contract.UpdatedAt = now
	if contract.CompletedAt == nil && (contract.Status == store.WorkSucceeded || contract.Status == store.WorkFailed) {
		contract.CompletedAt = &now
	}
	evidenceSum := sha256.Sum256([]byte(result.Evidence))
	receipt := store.ChangeReceipt{
		ID:         "receipt_" + contract.ID + "_" + fmt.Sprint(metadataInt(contract.Metadata, "steps")),
		WorkUnitID: contract.ID, CorrelationID: contract.CorrelationID, ContextSources: contract.Inputs,
		PolicyVersion: "acp-risk-v1", ArtifactRef: result.ArtifactRef, RollbackPoint: result.Rollback,
		CostTokens: result.Tokens, Outcome: contract.Status, FailureReason: failure,
		Verification: map[string]any{"checks": verification, "evidence_sha256": hex.EncodeToString(evidenceSum[:]), "evidence_bytes": len(result.Evidence)}, CreatedAt: now,
	}
	return c.events.WithTx(ctx, func(tx store.StoreTx) error {
		if err := tx.PutWorkContract(contract); err != nil {
			return err
		}
		if err := tx.AppendWorkReceipt(receipt); err != nil {
			return err
		}
		_, err := tx.AppendEvents(acpActivityEvent(contract, result, failure, true))
		return err
	})
}

// acpActivityEvent turns execution into an append-only life fact. The event is
// deliberately coarse: evidence content stays in the workspace/receipt, while
// the fact that she attempted, progressed, completed or failed enters the same
// history Dream can later remember. Receipts likewise carry evidence hashes,
// not raw private/external evidence text.
func acpActivityEvent(contract store.WorkContract, result StepResult, failure string, terminal bool) store.SourceEvent {
	instance, _ := contract.Metadata["instance_id"].(string)
	if instance == "" {
		instance = "littly"
	}
	step := metadataInt(contract.Metadata, "steps")
	status := "推进了"
	if terminal {
		if failure == "" {
			status = "完成了"
		} else {
			status = "没有完成"
		}
	}
	noun := "一件自己想做的长程事"
	if origin, _ := contract.Metadata["origin"].(string); origin == "human_suggestion" {
		noun = "一件被建议的长程事"
	}
	content := fmt.Sprintf("%s%s：%s", status, noun, compactAuditText(contract.Goal, 90))
	id := fmt.Sprintf("evt_%s_step_%d", contract.ID, step)
	if terminal {
		id += "_terminal"
	}
	sum := sha256.Sum256([]byte(result.Evidence))
	now := contract.UpdatedAt
	if now.IsZero() {
		now = contract.CreatedAt
	}
	return store.SourceEvent{
		ID: id, PersonID: instance, ConversationID: "internal", ConversationType: "internal",
		ActorID: instance, AudienceScope: store.AudienceAgentPrivate, Role: "system", Kind: store.EventKindActivity,
		Content: content,
		Payload: map[string]any{
			"work_unit": contract.ID, "step": step, "terminal": terminal,
			"artifact_ref": result.ArtifactRef, "rollback": result.Rollback,
			"tokens": result.Tokens, "failure": failure, "evidence_sha256": hex.EncodeToString(sum[:]),
			"origin": contract.Metadata["origin"], "source_goal_id": contract.Metadata["source_goal_id"],
		},
		OccurredAt: now, RecordedAt: now, CorrelationID: contract.CorrelationID,
	}
}

func compactAuditText(text string, maxRunes int) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return text
}

func metadataBool(metadata map[string]any, key string) bool {
	value, _ := metadata[key].(bool)
	return value
}

func metadataInt(metadata map[string]any, key string) int {
	switch value := metadata[key].(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	}
	return 0
}

func metadataInt64(metadata map[string]any, key string) int64 {
	switch value := metadata[key].(type) {
	case int64:
		return value
	case int:
		return int64(value)
	case float64:
		return int64(value)
	case json.Number:
		parsed, _ := value.Int64()
		return parsed
	}
	return 0
}

// SortActions gives callers a stable audit/order surface without pretending
// the agent is manually orchestrating machinery in her inner voice.
func SortActions(actions []Action) {
	sort.Slice(actions, func(i, j int) bool {
		if actions[i].Kind == actions[j].Kind {
			return actions[i].Target < actions[j].Target
		}
		return actions[i].Kind < actions[j].Kind
	})
}
