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
)

const MaxNowLines = 10
const maxNowLineChars = 120

// NowState is the structured answer to "what is she in the middle of right
// now". It is deliberately textual rather than a fake numerical emotion state.
type NowState struct {
	InstanceID string
	Doing      string
	Feeling    string
	Situation  []string
	OpenLoops  []string
	UpdatedAt  time.Time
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
	ID            string
	InstanceID    string
	Text          string
	Kind          string
	Status        string
	SourceEventID string
	DueAt         time.Time
	DueText       string
	CreatedAt     time.Time
	UpdatedAt     time.Time
	CompletedAt   time.Time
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
	case GoalOpen, GoalDone, GoalCancelled:
	default:
		return fmt.Errorf("goal %q status %q is invalid", goal.ID, goal.Status)
	}
	if goal.CreatedAt.IsZero() || goal.UpdatedAt.IsZero() {
		return fmt.Errorf("goal %q created/updated time is required", goal.ID)
	}
	return nil
}

const (
	GrowthShadow   = "shadow"
	GrowthApplied  = "applied"
	GrowthRejected = "rejected"
)

// GrowthProposal is a shadow-mode personality change proposal. It is evidence
// and a draft, never an automatic overwrite of who she is.
type GrowthProposal struct {
	ID               string
	InstanceID       string
	Summary          string
	PublicSelfDraft  string
	PrivateNotes     string
	EvidenceEventIDs []string
	Status           string
	CreatedAt        time.Time
}

func ValidateGrowthProposal(proposal GrowthProposal) error {
	if strings.TrimSpace(proposal.ID) == "" || strings.TrimSpace(proposal.InstanceID) == "" {
		return fmt.Errorf("growth proposal id and instance id are required")
	}
	if len(proposal.EvidenceEventIDs) == 0 {
		return fmt.Errorf("growth proposal %q requires evidence", proposal.ID)
	}
	if strings.TrimSpace(proposal.PublicSelfDraft) == "" {
		return fmt.Errorf("growth proposal %q public self draft is required", proposal.ID)
	}
	if containsMachineNoise(proposal.PublicSelfDraft) {
		return fmt.Errorf("growth proposal %q contains machine language", proposal.ID)
	}
	switch proposal.Status {
	case GrowthShadow, GrowthApplied, GrowthRejected:
	default:
		return fmt.Errorf("growth proposal %q status %q is invalid", proposal.ID, proposal.Status)
	}
	if proposal.CreatedAt.IsZero() {
		return fmt.Errorf("growth proposal %q created time is required", proposal.ID)
	}
	return nil
}

const maxSelfPublicChars = 2400

// SelfState is the versioned self-text surface. ImmutableBase is seeded by the
// owner; growth may only revise the public addendum through an evidence-bound
// proposal and never by silently overwriting the base.
type SelfState struct {
	InstanceID     string
	ImmutableBase  string
	PublicAddendum string
	PrivateSelf    string
	Version        int64
	UpdatedAt      time.Time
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
