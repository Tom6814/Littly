package store

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

// MigrationReport is the deterministic dry-run result for a v2 state export.
// It never mutates either side: it tells the operator what can become v3
// evidence, what needs review, and what must be dropped as machine residue.
type MigrationReport struct {
	InputPath              string    `json:"input_path"`
	GeneratedAt            time.Time `json:"generated_at"`
	MessagesTotal          int       `json:"messages_total"`
	MessageEventsPlanned   int       `json:"message_events_planned"`
	MessagesSkipped        int       `json:"messages_skipped"`
	MemoriesTotal          int       `json:"memories_total"`
	MemoriesPlanned        int       `json:"memories_planned"`
	MemoriesNeedReview     int       `json:"memories_need_review"`
	MemoriesDropped        int       `json:"memories_dropped"`
	DiariesPlanned         int       `json:"diaries_planned"`
	PeoplePlanned          int       `json:"people_planned"`
	AccountBindingsPlanned int       `json:"account_bindings_planned"`
	AccountBindingsReview  int       `json:"account_bindings_review"`
	GoalsNeedReview        int       `json:"goals_need_review"`
	MachineRowsDropped     int       `json:"machine_rows_dropped"`
	Warnings               []string  `json:"warnings,omitempty"`
}

// MemoryMigrationCandidate is a reviewable conversion candidate. It does not
// become v3 memory unless every source reference resolves to imported evidence.
type MemoryMigrationCandidate struct {
	LegacyID       string   `json:"legacy_id"`
	TargetID       string   `json:"target_id,omitempty"`
	Text           string   `json:"text"`
	Kind           string   `json:"kind"`
	SourceEventIDs []string `json:"source_event_ids,omitempty"`
	AudienceScope  string   `json:"audience_scope"`
	AudiencePeople []string `json:"audience_people_ids,omitempty"`
	Decision       string   `json:"decision"` // import|review|drop
	Reason         string   `json:"reason,omitempty"`
}

// AccountBindingCandidate is a conservative people/account migration row.
// v2 had no explicit verified flag, so only behavioral evidence may auto-bind.
type AccountBindingCandidate struct {
	LegacyPersonID string   `json:"legacy_person_id"`
	Channel        string   `json:"channel"`
	ExternalID     string   `json:"external_id"`
	ConversationID string   `json:"conversation_id,omitempty"`
	EvidenceIDs    []string `json:"evidence_ids,omitempty"`
	Decision       string   `json:"decision"` // import|review|drop
	Reason         string   `json:"reason,omitempty"`
}

// MigrationPlan is the full dry-run artifact. The report is compact; candidate
// rows carry enough detail for review without copying the entire v2 state.
type MigrationPlan struct {
	Report            MigrationReport            `json:"report"`
	MessageEventIDs   []string                   `json:"message_event_ids"`
	DiaryEventIDs     []string                   `json:"diary_event_ids"`
	MemoryCandidates  []MemoryMigrationCandidate `json:"memory_candidates"`
	BindingCandidates []AccountBindingCandidate  `json:"binding_candidates,omitempty"`
	SkippedMessageIDs []string                   `json:"skipped_message_ids,omitempty"`
}

// AnalyzeV2StateFile reads a v2 state export without opening or mutating the
// live v2 runtime. It is intentionally an offline migration tool.
func AnalyzeV2StateFile(path string, now time.Time) (MigrationPlan, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return MigrationPlan{}, err
	}
	var state State
	if err := json.Unmarshal(raw, &state); err != nil {
		return MigrationPlan{}, fmt.Errorf("read v2 state: %w", err)
	}
	plan := AnalyzeV2State(state, now)
	plan.Report.InputPath = path
	return plan, nil
}

// AnalyzeV2State is deterministic: the same v2 export produces the same plan.
func AnalyzeV2State(state State, now time.Time) MigrationPlan {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	plan := MigrationPlan{Report: MigrationReport{GeneratedAt: now.UTC()}}
	seen := map[string]bool{}
	validSources := map[string]bool{}
	for _, message := range state.Messages {
		plan.Report.MessagesTotal++
		if strings.TrimSpace(message.ID) == "" || strings.TrimSpace(message.Content) == "" || seen[message.ID] {
			plan.Report.MessagesSkipped++
			if message.ID != "" {
				plan.SkippedMessageIDs = append(plan.SkippedMessageIDs, message.ID)
			}
			continue
		}
		seen[message.ID] = true
		validSources[message.ID] = true
		plan.MessageEventIDs = append(plan.MessageEventIDs, message.ID)
		plan.Report.MessageEventsPlanned++
	}
	sort.Strings(plan.MessageEventIDs)
	for _, memory := range state.Memories {
		plan.Report.MemoriesTotal++
		candidate := migrateMemoryCandidate(memory, validSources)
		plan.MemoryCandidates = append(plan.MemoryCandidates, candidate)
		switch candidate.Decision {
		case "import":
			plan.Report.MemoriesPlanned++
		case "review":
			plan.Report.MemoriesNeedReview++
		default:
			plan.Report.MemoriesDropped++
		}
	}
	for _, diary := range state.Diaries {
		if strings.TrimSpace(diary.ID) == "" || strings.TrimSpace(diary.Content) == "" {
			continue
		}
		plan.DiaryEventIDs = append(plan.DiaryEventIDs, "migration_diary_"+diary.ID)
		plan.Report.DiariesPlanned++
	}
	sort.Strings(plan.DiaryEventIDs)
	analyzeLegacyPeopleBindings(state, &plan)
	for _, goal := range state.Goals {
		if strings.TrimSpace(goal.ID) != "" && strings.TrimSpace(goal.Title) != "" {
			plan.Report.GoalsNeedReview++
		}
	}
	plan.Report.MachineRowsDropped = len(state.Activities) + len(state.Heartbeats) + len(state.HeartbeatRuns) + len(state.ReplyDecisions) + len(state.Outbox) + len(state.Approvals) + len(state.Dreams) + len(state.Events)
	if plan.Report.MemoriesNeedReview > 0 {
		plan.Report.Warnings = append(plan.Report.Warnings, "部分 v2 记忆缺少可回溯 source ids，必须人工确认或丢弃")
	}
	if plan.Report.GoalsNeedReview > 0 {
		plan.Report.Warnings = append(plan.Report.Warnings, "v2 goals 没有可靠证据链，默认进入人工 review，不自动迁移")
	}
	if plan.Report.AccountBindingsReview > 0 {
		plan.Report.Warnings = append(plan.Report.Warnings, "部分 v2 渠道身份缺少行为证据或存在冲突，默认进入人工 review，不自动绑定")
	}
	return plan
}

func analyzeLegacyPeopleBindings(state State, plan *MigrationPlan) {
	people := append([]Person(nil), state.People...)
	if state.Person != nil {
		found := false
		for _, person := range people {
			if person.ID == state.Person.ID {
				found = true
				break
			}
		}
		if !found {
			people = append(people, *state.Person)
		}
	}
	type key struct{ channel, external string }
	seenKeys := map[key][]string{}
	for _, person := range people {
		channel := strings.TrimSpace(person.Channel)
		external := strings.TrimSpace(person.ExternalID)
		if channel == "" || external == "" {
			continue
		}
		seenKeys[key{channel, external}] = append(seenKeys[key{channel, external}], person.ID)
	}
	for _, person := range people {
		if strings.TrimSpace(person.ID) == "" || strings.TrimSpace(person.DisplayName) == "" {
			continue
		}
		plan.Report.PeoplePlanned++
		channel := strings.TrimSpace(person.Channel)
		external := strings.TrimSpace(person.ExternalID)
		candidate := AccountBindingCandidate{LegacyPersonID: person.ID, Channel: channel, ExternalID: external}
		if channel == "" || external == "" {
			candidate.Decision = "review"
			candidate.Reason = "missing channel or external id"
			plan.BindingCandidates = append(plan.BindingCandidates, candidate)
			plan.Report.AccountBindingsReview++
			continue
		}
		if owners := seenKeys[key{channel, external}]; len(owners) != 1 {
			candidate.Decision = "review"
			candidate.Reason = "channel identity is ambiguous"
			plan.BindingCandidates = append(plan.BindingCandidates, candidate)
			plan.Report.AccountBindingsReview++
			continue
		}
		evidence := []string{}
		conversationID := ""
		for _, message := range state.Messages {
			if message.PeopleID == person.ID && message.Channel == channel && strings.TrimSpace(message.ID) != "" {
				evidence = append(evidence, message.ID)
				if conversationID == "" {
					conversationID = message.ConversationID
				}
			}
		}
		sort.Strings(evidence)
		if len(evidence) == 0 {
			candidate.Decision = "review"
			candidate.Reason = "no behavioral evidence for this channel identity"
			plan.Report.AccountBindingsReview++
		} else {
			candidate.Decision = "import"
			candidate.EvidenceIDs = evidence
			candidate.ConversationID = conversationID
			plan.Report.AccountBindingsPlanned++
		}
		plan.BindingCandidates = append(plan.BindingCandidates, candidate)
	}
}

func migrateMemoryCandidate(memory Memory, validSources map[string]bool) MemoryMigrationCandidate {
	text := strings.TrimSpace(memory.Body)
	if text == "" {
		text = strings.TrimSpace(memory.Title)
	}
	candidate := MemoryMigrationCandidate{
		LegacyID: memory.ID, Text: text, Kind: memory.Kind,
		AudienceScope: audienceForLegacyMemory(memory), AudiencePeople: legacyMemoryAudience(memory),
	}
	if memory.Status != "" && memory.Status != "active" {
		candidate.Decision = "drop"
		candidate.Reason = "legacy memory is not active"
		return candidate
	}
	if text == "" {
		candidate.Decision = "drop"
		candidate.Reason = "empty memory"
		return candidate
	}
	resolved := []string{}
	unresolved := []string{}
	for _, id := range memory.SourceIDs {
		if validSources[id] {
			resolved = append(resolved, id)
		} else {
			unresolved = append(unresolved, id)
		}
	}
	if len(memory.SourceIDs) == 0 {
		candidate.Decision = "review"
		candidate.Reason = "no source evidence"
		return candidate
	}
	if len(unresolved) > 0 || len(resolved) == 0 {
		candidate.Decision = "review"
		candidate.Reason = "source evidence does not resolve"
		candidate.SourceEventIDs = resolved
		return candidate
	}
	candidate.Decision = "import"
	candidate.SourceEventIDs = resolved
	candidate.TargetID = "migration_memory_" + memory.ID
	return candidate
}

func audienceForLegacyMemory(memory Memory) string {
	switch memory.Visibility {
	case "public":
		return AudienceAgentPublic
	case "relationship":
		if len(legacyMemoryAudience(memory)) > 0 {
			return AudienceDyadPrivate
		}
		return AudienceUnknownScope
	case "private":
		return AudienceAgentPrivate
	default:
		return AudienceUnknownScope
	}
}

func legacyMemoryAudience(memory Memory) []string {
	if memory.VisibilityPeopleID != "" {
		return []string{memory.VisibilityPeopleID}
	}
	out := append([]string(nil), memory.PeopleIDs...)
	sort.Strings(out)
	return out
}
