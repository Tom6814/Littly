// Package persona owns structured self-state, goals and commitments. NOW is
// not a freely overwritten Markdown scratch file; it is a small validated
// state object rendered into first-person context.
package persona

import (
	"fmt"
	"strings"
	"time"
)

const (
	GoalOpen      = "open"
	GoalDone      = "done"
	GoalCancelled = "cancelled"
	GoalFailed    = "failed"
)

const MaxNowLines = 10
const maxNowLineChars = 120

// NowState is the structured answer to "what is she in the middle of right
// now". It is deliberately textual rather than a fake numerical emotion state.
type NowState struct {
	InstanceID string    `json:"instance_id"`
	Doing      string    `json:"doing"`
	Feeling    string    `json:"feeling"`
	Situation  []string  `json:"situation"`
	OpenLoops  []string  `json:"open_loops"`
	UpdatedAt  time.Time `json:"updated_at"`
}

const (
	WorkspaceNote  = "note"
	WorkspaceDraft = "draft"
	WorkspaceSkill = "skill"
)

// WorkspaceItem is mutable working surface, not memory and not fact. Notes and
// drafts explain what she is currently shaping; skills describe how she knows
// to do something. Neither may masquerade as lived experience.
type WorkspaceItem struct {
	ID             string    `json:"id"`
	InstanceID     string    `json:"instance_id"`
	Kind           string    `json:"kind"`
	Title          string    `json:"title"`
	Body           string    `json:"body"`
	SourceEventIDs []string  `json:"source_event_ids,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func ValidateWorkspaceItem(item WorkspaceItem) error {
	if strings.TrimSpace(item.ID) == "" || strings.TrimSpace(item.InstanceID) == "" {
		return fmt.Errorf("workspace item id and instance id are required")
	}
	switch item.Kind {
	case WorkspaceNote, WorkspaceDraft, WorkspaceSkill:
	default:
		return fmt.Errorf("workspace item kind %q is invalid", item.Kind)
	}
	if strings.TrimSpace(item.Title) == "" || strings.TrimSpace(item.Body) == "" {
		return fmt.Errorf("workspace item title and body are required")
	}
	if item.CreatedAt.IsZero() || item.UpdatedAt.IsZero() {
		return fmt.Errorf("workspace item created/updated time is required")
	}
	return nil
}

type WorkspaceQuery struct {
	InstanceID string
	Kind       string
	Text       string
	Limit      int
}

// NowPatch is the safe update surface exposed to tools. There is no generic
// file overwrite and no arbitrary Markdown injection surface.
type NowPatch struct {
	Doing     *string
	Feeling   *string
	Situation []string
	OpenLoops []string
	// ReplaceSituation/ReplaceOpenLoops make list replacement explicit. When
	// false, non-empty list entries are appended and deduplicated.
	ReplaceSituation bool
	ReplaceOpenLoops bool
}

func ApplyNowPatch(state NowState, patch NowPatch, at time.Time) (NowState, error) {
	if patch.Doing != nil {
		state.Doing = strings.TrimSpace(*patch.Doing)
	}
	if patch.Feeling != nil {
		state.Feeling = strings.TrimSpace(*patch.Feeling)
	}
	if patch.ReplaceSituation {
		state.Situation = cleanLines(patch.Situation)
	} else {
		state.Situation = appendLines(state.Situation, patch.Situation)
	}
	if patch.ReplaceOpenLoops {
		state.OpenLoops = cleanLines(patch.OpenLoops)
	} else {
		state.OpenLoops = appendLines(state.OpenLoops, patch.OpenLoops)
	}
	state.UpdatedAt = at
	return state, ValidateNowState(state)
}

func ValidateNowState(state NowState) error {
	if strings.TrimSpace(state.InstanceID) == "" {
		return fmt.Errorf("now state instance id is required")
	}
	lines := renderedLines(state)
	if len(lines) > MaxNowLines {
		return fmt.Errorf("now state has %d lines, maximum %d", len(lines), MaxNowLines)
	}
	for _, line := range lines {
		if len([]rune(line)) > maxNowLineChars {
			return fmt.Errorf("now state line is too long")
		}
		if containsMachineNoise(line) {
			return fmt.Errorf("now state contains operational machine language")
		}
	}
	return nil
}

func RenderNow(state NowState) string {
	return strings.Join(renderedLines(state), "\n")
}

func renderedLines(state NowState) []string {
	lines := []string{}
	if text := strings.TrimSpace(state.Doing); text != "" {
		lines = append(lines, "此刻你正在："+text)
	}
	if text := strings.TrimSpace(state.Feeling); text != "" {
		lines = append(lines, "你感觉："+text)
	}
	for _, item := range cleanLines(state.Situation) {
		lines = append(lines, "你注意到："+item)
	}
	for _, item := range cleanLines(state.OpenLoops) {
		lines = append(lines, "还没放下的事："+item)
	}
	return lines
}

func cleanLines(input []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, item := range input {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return out
}

func appendLines(existing, addition []string) []string {
	return cleanLines(append(append([]string{}, existing...), addition...))
}

func containsMachineNoise(text string) bool {
	lower := strings.ToLower(text)
	for _, token := range []string{"corr_id", "correlation", "seq cursor", "prompt block", "retry budget", "outbox", "gate 1", "gate 2", "tool_call"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

// Goal is an intention or commitment. Commitments must cite the assistant
// source event that created them; goals without provenance cannot become part
// of her continuity.
type Goal struct {
	ID            string `json:"id"`
	InstanceID    string `json:"instance_id"`
	Text          string `json:"text"`
	Kind          string `json:"kind"`
	Status        string `json:"status"`
	SourceEventID string `json:"source_event_id"`
	// TargetPersonID is the person this intention concerns, when one exists.
	// It is social routing context, not permission ownership.
	TargetPersonID string    `json:"target_person_id,omitempty"`
	DueAt          time.Time `json:"due_at"`
	DueText        string    `json:"due_text"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	CompletedAt    time.Time `json:"completed_at"`
}

func ValidateGoal(goal Goal) error {
	if strings.TrimSpace(goal.ID) == "" || strings.TrimSpace(goal.InstanceID) == "" {
		return fmt.Errorf("goal id and instance id are required")
	}
	if strings.TrimSpace(goal.Text) == "" {
		return fmt.Errorf("goal %q text is required", goal.ID)
	}
	if strings.TrimSpace(goal.SourceEventID) == "" {
		return fmt.Errorf("goal %q must cite its source event", goal.ID)
	}
	switch goal.Status {
	case GoalOpen, GoalDone, GoalCancelled, GoalFailed:
	default:
		return fmt.Errorf("goal %q status %q is invalid", goal.ID, goal.Status)
	}
	if goal.CreatedAt.IsZero() || goal.UpdatedAt.IsZero() {
		return fmt.Errorf("goal %q created/updated time is required", goal.ID)
	}
	return nil
}

const (
	GrowthShadow    = "shadow"
	GrowthApplied   = "applied"
	GrowthRejected  = "rejected"
	GrowthCompleted = "completed"
)

const (
	GrowthOutcomeNoChange    = "no_change"
	GrowthOutcomeObservation = "observation"
	GrowthOutcomeRevision    = "revision"
)

const (
	GrowthScopeMood        = "mood"
	GrowthScopeTendency    = "tendency"
	GrowthScopeStableTrait = "stable_trait"
	GrowthScopeValues      = "values"
	GrowthScopeContextual  = "contextual"
)

// GrowthProposal is an evidence-bound record of one reflective pass. Its
// outcome distinguishes a successful no-change pass, a subconscious observation
// and a local self revision. It is audit/continuity state, never a routine
// owner-approval queue.
type GrowthProposal struct {
	ID          string      `json:"id"`
	InstanceID  string      `json:"instance_id"`
	Outcome     string      `json:"outcome"`
	Scope       string      `json:"scope"`
	Summary     string      `json:"summary"`
	Observation string      `json:"observation,omitempty"`
	Patches     []SelfPatch `json:"patches,omitempty"`
	BaseVersion int64       `json:"base_version"`
	// PublicSelfDraft is the resulting audit snapshot after local patches, not
	// a model-authored whole-person replacement draft.
	PublicSelfDraft  string    `json:"public_self_draft"`
	PrivateNotes     string    `json:"private_notes"`
	EvidenceEventIDs []string  `json:"evidence_event_ids"`
	Status           string    `json:"status"`
	CreatedAt        time.Time `json:"created_at"`
}

func ValidateGrowthProposal(proposal GrowthProposal) error {
	if strings.TrimSpace(proposal.ID) == "" || strings.TrimSpace(proposal.InstanceID) == "" {
		return fmt.Errorf("growth proposal id and instance id are required")
	}
	if strings.TrimSpace(proposal.Summary) == "" {
		return fmt.Errorf("growth proposal %q summary is required", proposal.ID)
	}
	switch proposal.Outcome {
	case GrowthOutcomeNoChange:
		if len(proposal.Patches) != 0 || strings.TrimSpace(proposal.PublicSelfDraft) != "" {
			return fmt.Errorf("growth no-change outcome must not revise self")
		}
	case GrowthOutcomeObservation:
		if strings.TrimSpace(proposal.Observation) == "" {
			return fmt.Errorf("growth observation text is required")
		}
		if len(proposal.EvidenceEventIDs) == 0 {
			return fmt.Errorf("growth observation requires evidence")
		}
		if len(proposal.Patches) != 0 || strings.TrimSpace(proposal.PublicSelfDraft) != "" {
			return fmt.Errorf("growth observation must not revise self")
		}
	case GrowthOutcomeRevision:
		if len(proposal.EvidenceEventIDs) == 0 {
			return fmt.Errorf("growth revision requires evidence")
		}
		if len(proposal.Patches) == 0 {
			return fmt.Errorf("growth revision requires local self patches")
		}
		if strings.TrimSpace(proposal.PublicSelfDraft) == "" {
			return fmt.Errorf("growth revision requires the resulting self snapshot")
		}
	default:
		return fmt.Errorf("growth outcome %q is invalid", proposal.Outcome)
	}
	switch proposal.Scope {
	case GrowthScopeMood, GrowthScopeTendency, GrowthScopeStableTrait, GrowthScopeValues, GrowthScopeContextual:
	default:
		return fmt.Errorf("growth scope %q is invalid", proposal.Scope)
	}
	if proposal.Outcome == GrowthOutcomeRevision {
		if proposal.BaseVersion <= 0 {
			return fmt.Errorf("growth revision requires a positive base version; legacy base_version=0 proposals must be rejected and regenerated")
		}
		allowedSection := ""
		switch proposal.Scope {
		case GrowthScopeMood:
			return fmt.Errorf("mood is transient and cannot revise self")
		case GrowthScopeTendency:
			allowedSection = SelfSectionRecent
		case GrowthScopeStableTrait, GrowthScopeValues:
			allowedSection = SelfSectionStable
		case GrowthScopeContextual:
			allowedSection = SelfSectionContextual
		}
		for _, patch := range proposal.Patches {
			if err := ValidateSelfPatch(patch); err != nil {
				return err
			}
			if patch.Section != allowedSection {
				return fmt.Errorf("%s revision may only patch the %s section", proposal.Scope, allowedSection)
			}
		}
	}
	if containsMachineNoise(proposal.PublicSelfDraft) || containsMachineNoise(proposal.Observation) {
		return fmt.Errorf("growth proposal %q contains machine language", proposal.ID)
	}
	switch proposal.Status {
	case GrowthShadow, GrowthApplied, GrowthRejected, GrowthCompleted:
	default:
		return fmt.Errorf("growth proposal %q status %q is invalid", proposal.ID, proposal.Status)
	}
	if proposal.CreatedAt.IsZero() {
		return fmt.Errorf("growth proposal %q created time is required", proposal.ID)
	}
	return nil
}

// DiffSelfText is a compact human-readable line diff used for audit/history.
// It is not a semantic merge algorithm; rollback always creates a new version
// copied from a complete historical snapshot.
func DiffSelfText(before, after string) string {
	beforeLines := cleanLines(strings.Split(before, "\n"))
	afterLines := cleanLines(strings.Split(after, "\n"))
	beforeSet := map[string]bool{}
	for _, line := range beforeLines {
		beforeSet[line] = true
	}
	afterSet := map[string]bool{}
	for _, line := range afterLines {
		afterSet[line] = true
	}
	added := []string{}
	removed := []string{}
	for _, line := range afterLines {
		if !beforeSet[line] {
			added = append(added, line)
		}
	}
	for _, line := range beforeLines {
		if !afterSet[line] {
			removed = append(removed, line)
		}
	}
	parts := []string{}
	if len(added) > 0 {
		parts = append(parts, "新增："+strings.Join(added, " / "))
	}
	if len(removed) > 0 {
		parts = append(parts, "移除："+strings.Join(removed, " / "))
	}
	if len(parts) == 0 {
		return "无文本变化"
	}
	return strings.Join(parts, "；")
}

const maxSelfPublicChars = 2400

// SelfState is the versioned self-text surface. ImmutableBase is seeded by the
// owner; growth may only revise the public addendum through an evidence-bound
// proposal and never by silently overwriting the base.
type SelfState struct {
	InstanceID     string    `json:"instance_id"`
	ImmutableBase  string    `json:"immutable_base"`
	PublicAddendum string    `json:"public_addendum"`
	PrivateSelf    string    `json:"private_self"`
	Version        int64     `json:"version"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func ValidateSelfState(state SelfState) error {
	if strings.TrimSpace(state.InstanceID) == "" {
		return fmt.Errorf("self state instance id is required")
	}
	if strings.TrimSpace(state.ImmutableBase) == "" {
		return fmt.Errorf("self immutable base is required")
	}
	if len([]rune(state.PublicAddendum)) > maxSelfPublicChars {
		return fmt.Errorf("self public addendum exceeds %d chars", maxSelfPublicChars)
	}
	if containsMachineNoise(state.PublicAddendum) {
		return fmt.Errorf("self public addendum contains machine language")
	}
	if state.Version < 0 || state.UpdatedAt.IsZero() {
		return fmt.Errorf("self state version and updated time are required")
	}
	return nil
}
