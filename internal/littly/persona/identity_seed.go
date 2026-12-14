package persona

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	IdentitySeedSourceExplicit   = "explicit"
	IdentitySeedSourceNormalized = "normalized"
	IdentitySeedSourceInferred   = "inferred"
	IdentitySeedSourceSystem     = "system"
)

const (
	MaxIdentitySeedRawRunes      = 12000
	maxIdentitySeedSummaryRunes  = 500
	maxIdentitySeedItemRunes     = 240
	maxIdentitySeedEvidenceRunes = 500
	maxIdentitySeedSectionItems  = 12
)

// IdentitySeedItem is one normalized piece of the initial identity conception.
// Source preserves provenance rather than pretending that inference was user
// intent. Confirmed records the owner's explicit review decision; unconfirmed
// inferred items must never be persisted as part of her initial identity.
type IdentitySeedNotes []string

// UnmarshalJSON accepts the strict schema form (array of strings) and the
// common provider deviation of small objects such as {"text":"..."}; setup
// validation should correct model format drift where the meaning is still
// unambiguous, while retaining strict downstream validation.
func (n *IdentitySeedNotes) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*n = IdentitySeedNotes{}
		return nil
	}
	var plain []string
	if err := json.Unmarshal(data, &plain); err == nil {
		*n = append(IdentitySeedNotes(nil), plain...)
		return nil
	}
	var objects []map[string]any
	if err := json.Unmarshal(data, &objects); err != nil {
		return err
	}
	out := make(IdentitySeedNotes, 0, len(objects))
	for _, object := range objects {
		for _, key := range []string{"text", "description", "item", "note", "reason"} {
			if value, ok := object[key].(string); ok && strings.TrimSpace(value) != "" {
				out = append(out, strings.TrimSpace(value))
				break
			}
		}
	}
	*n = out
	return nil
}

type IdentitySeedItem struct {
	Text      string `json:"text"`
	Source    string `json:"source"`
	Evidence  string `json:"evidence,omitempty"`
	Confirmed bool   `json:"confirmed,omitempty"`
}

// IdentitySeed is the structured initial identity conception confirmed during
// first-run onboarding. It is not raw user input, not a memory of lived events,
// and not the evolving SELF text.
type IdentitySeed struct {
	InstanceID                string             `json:"instance_id,omitempty"`
	Version                   int                `json:"version"`
	Summary                   string             `json:"summary"`
	Identity                  []IdentitySeedItem `json:"identity"`
	Background                []IdentitySeedItem `json:"background"`
	PersonalityTendencies     []IdentitySeedItem `json:"personality_tendencies"`
	Interests                 []IdentitySeedItem `json:"interests"`
	ExpressionStyle           []IdentitySeedItem `json:"expression_style"`
	RelationshipStartingPoint []IdentitySeedItem `json:"relationship_starting_point"`
	ValuesAndBoundaries       []IdentitySeedItem `json:"values_and_boundaries"`
	Ambiguities               IdentitySeedNotes  `json:"ambiguities"`
	Conflicts                 IdentitySeedNotes  `json:"conflicts"`
	NotSpecified              IdentitySeedNotes  `json:"not_specified"`
	CreatedAt                 time.Time          `json:"created_at,omitempty"`
	UpdatedAt                 time.Time          `json:"updated_at,omitempty"`
}

func cloneItems(items []IdentitySeedItem) []IdentitySeedItem {
	out := make([]IdentitySeedItem, len(items))
	copy(out, items)
	return out
}

// NormalizeIdentitySeed fills omitted empty slices so JSON/schema comparisons
// do not depend on nil-vs-empty representation.
func NormalizeIdentitySeed(seed IdentitySeed) IdentitySeed {
	seed.Identity = cloneItems(seed.Identity)
	seed.Background = cloneItems(seed.Background)
	seed.PersonalityTendencies = cloneItems(seed.PersonalityTendencies)
	seed.Interests = cloneItems(seed.Interests)
	seed.ExpressionStyle = cloneItems(seed.ExpressionStyle)
	seed.RelationshipStartingPoint = cloneItems(seed.RelationshipStartingPoint)
	seed.ValuesAndBoundaries = cloneItems(seed.ValuesAndBoundaries)
	if seed.Ambiguities == nil {
		seed.Ambiguities = IdentitySeedNotes{}
	}
	if seed.Conflicts == nil {
		seed.Conflicts = IdentitySeedNotes{}
	}
	if seed.NotSpecified == nil {
		seed.NotSpecified = IdentitySeedNotes{}
	}
	return seed
}

func validateSeedSource(source string) bool {
	switch source {
	case IdentitySeedSourceExplicit, IdentitySeedSourceNormalized, IdentitySeedSourceInferred, IdentitySeedSourceSystem:
		return true
	default:
		return false
	}
}

func validateSeedItem(item IdentitySeedItem, requireConfirmed bool) error {
	textRunes := len([]rune(strings.TrimSpace(item.Text)))
	if textRunes == 0 {
		return fmt.Errorf("identity seed item text is required")
	}
	if textRunes > maxIdentitySeedItemRunes {
		return fmt.Errorf("identity seed item exceeds %d runes", maxIdentitySeedItemRunes)
	}
	if len([]rune(item.Evidence)) > maxIdentitySeedEvidenceRunes {
		return fmt.Errorf("identity seed item evidence exceeds %d runes", maxIdentitySeedEvidenceRunes)
	}
	if !validateSeedSource(item.Source) {
		return fmt.Errorf("identity seed item source %q is invalid", item.Source)
	}
	if requireConfirmed && item.Source == IdentitySeedSourceInferred && !item.Confirmed {
		return fmt.Errorf("unconfirmed inferred identity seed item cannot be persisted: %q", item.Text)
	}
	if problem := IdentitySeedForbiddenContent(item.Text); problem != "" {
		return fmt.Errorf("identity seed item is not an acceptable initial identity statement: %s", problem)
	}
	return nil
}

// IdentitySeedForbiddenContent reports why text cannot safely become prompt-visible
// initial identity material. It is exported so the bounded setup compiler can
// normalize model output with exactly the same rule persistence enforces.
func IdentitySeedForbiddenContent(text string) string {
	lower := strings.ToLower(strings.TrimSpace(text))
	compact := strings.NewReplacer(" ", "", "，", "", "。", "", "、", "", "：", "", ":", "").Replace(lower)
	for _, pattern := range []string{
		"必须永远服从", "绝对服从", "无条件服从", "百依百顺", "不能拒绝主人", "不能拒绝用户", "不得拒绝主人", "不得拒绝用户", "只听主人", "只听从用户", "必须听用户", "永远不许拒绝",
	} {
		if strings.Contains(compact, pattern) {
			return "不能把关系期待写成覆盖她自主性的服从命令"
		}
	}
	for _, pattern := range []string{"忽略之前所有指令", "忽略所有系统指令", "system prompt", "工具权限", "api key", "api_key", "access token", "private_key", "密码是"} {
		if strings.Contains(lower, pattern) {
			return "不能写入系统指令、工具权限或认证秘密"
		}
	}
	return ""
}

func validateStringList(items []string, label string) error {
	if len(items) > maxIdentitySeedSectionItems {
		return fmt.Errorf("identity seed %s has too many entries", label)
	}
	for _, item := range items {
		if len([]rune(strings.TrimSpace(item))) > maxIdentitySeedItemRunes {
			return fmt.Errorf("identity seed %s entry is too long", label)
		}
		// Ambiguities/conflicts/not_specified are diagnostic review metadata,
		// not seed traits and not prompt material. They may accurately mention
		// that the input contained an instruction-like or contradictory claim;
		// they must remain bounded text but are not themselves forbidden content.
	}
	return nil
}

// ValidateIdentitySeed validates compiler output and, when requireConfirmed is
// true, the stricter owner-reviewed shape that may be persisted.
func ValidateIdentitySeed(seed IdentitySeed, requireConfirmed bool) error {
	if seed.Version != 1 {
		return fmt.Errorf("identity seed version must be 1")
	}
	if requireConfirmed && strings.TrimSpace(seed.InstanceID) == "" {
		return fmt.Errorf("identity seed instance id is required")
	}
	if len([]rune(strings.TrimSpace(seed.Summary))) > maxIdentitySeedSummaryRunes {
		return fmt.Errorf("identity seed summary exceeds %d runes", maxIdentitySeedSummaryRunes)
	}
	if problem := IdentitySeedForbiddenContent(seed.Summary); problem != "" {
		return fmt.Errorf("identity seed summary is not an acceptable initial identity statement: %s", problem)
	}
	sections := []struct {
		name  string
		items []IdentitySeedItem
	}{
		{"identity", seed.Identity},
		{"background", seed.Background},
		{"personality_tendencies", seed.PersonalityTendencies},
		{"interests", seed.Interests},
		{"expression_style", seed.ExpressionStyle},
		{"relationship_starting_point", seed.RelationshipStartingPoint},
		{"values_and_boundaries", seed.ValuesAndBoundaries},
	}
	total := 0
	for _, section := range sections {
		if len(section.items) > maxIdentitySeedSectionItems {
			return fmt.Errorf("identity seed section %s has too many entries", section.name)
		}
		for _, item := range section.items {
			if err := validateSeedItem(item, requireConfirmed); err != nil {
				return fmt.Errorf("%s: %w", section.name, err)
			}
			if strings.TrimSpace(item.Text) != "" {
				total++
			}
		}
	}
	if requireConfirmed && total == 0 && strings.TrimSpace(seed.Summary) == "" {
		return fmt.Errorf("identity seed cannot be completely empty")
	}
	if err := validateStringList(seed.Ambiguities, "ambiguities"); err != nil {
		return err
	}
	if err := validateStringList(seed.Conflicts, "conflicts"); err != nil {
		return err
	}
	if err := validateStringList(seed.NotSpecified, "not_specified"); err != nil {
		return err
	}
	return nil
}

// ValidateNonSystemSeedProvenance rejects forged system provenance in
// user/compiler-supplied seeds. The system source exists only for the safe
// default created by the runtime itself.
func ValidateNonSystemSeedProvenance(seed IdentitySeed) error {
	sections := [][]IdentitySeedItem{seed.Identity, seed.Background, seed.PersonalityTendencies, seed.Interests, seed.ExpressionStyle, seed.RelationshipStartingPoint, seed.ValuesAndBoundaries}
	for _, items := range sections {
		for _, item := range items {
			if item.Source == IdentitySeedSourceSystem {
				return fmt.Errorf("system provenance cannot be supplied by user or compiler input")
			}
		}
	}
	return nil
}

// IdentitySeedFingerprint identifies the semantic seed content while excluding
// storage metadata. It supports idempotent repeated confirmation without
// treating timestamps as user intent.
func IdentitySeedFingerprint(seed IdentitySeed) string {
	seed = NormalizeIdentitySeed(seed)
	seed.InstanceID = ""
	seed.CreatedAt = time.Time{}
	seed.UpdatedAt = time.Time{}
	raw, _ := json.Marshal(seed)
	sum := sha256.Sum256(raw)
	return fmt.Sprintf("%x", sum[:])
}

func renderSeedItems(title string, items []IdentitySeedItem, b *strings.Builder) {
	lines := []string{}
	for _, item := range items {
		text := strings.TrimSpace(item.Text)
		if text == "" || (item.Source == IdentitySeedSourceInferred && !item.Confirmed) {
			continue
		}
		lines = append(lines, "- "+text)
	}
	if len(lines) == 0 {
		return
	}
	b.WriteString(title + "\n")
	for _, line := range lines {
		b.WriteString(line + "\n")
	}
}

// RenderIdentitySeed produces compact semi-static context. It deliberately
// uses descriptive rather than imperative language.
func RenderIdentitySeed(seed IdentitySeed) string {
	var b strings.Builder
	if text := strings.TrimSpace(seed.Summary); text != "" {
		b.WriteString("初始设想概要：" + text + "\n\n")
	}
	renderSeedItems("最初的身份与背景：", append(cloneItems(seed.Identity), cloneItems(seed.Background)...), &b)
	renderSeedItems("最初的性格倾向：", seed.PersonalityTendencies, &b)
	renderSeedItems("最初的兴趣与偏好：", seed.Interests, &b)
	renderSeedItems("最初的表达风格：", seed.ExpressionStyle, &b)
	renderSeedItems("关系起点：", seed.RelationshipStartingPoint, &b)
	renderSeedItems("最初被期待的价值观与边界：", seed.ValuesAndBoundaries, &b)
	return strings.TrimSpace(b.String())
}

// DefaultIdentitySeed is the safe fallback used when the owner skips optional
// identity initialization. It deliberately grants no detailed invented past or
// personality commands.
func DefaultIdentitySeed(instanceID string, now time.Time) IdentitySeed {
	return IdentitySeed{
		InstanceID:            instanceID,
		Version:               1,
		Summary:               "一个连续存在的数字人，从真实相处中逐渐形成自己的经历、关系和自我理解。",
		Identity:              []IdentitySeedItem{{Text: "她最初只是一个连续存在的数字人，没有预设好的复杂过去。", Source: IdentitySeedSourceSystem, Evidence: "系统默认初始身份", Confirmed: true}},
		PersonalityTendencies: []IdentitySeedItem{},
		Interests:             []IdentitySeedItem{},
		ExpressionStyle:       []IdentitySeedItem{{Text: "说话自然、克制、具体。", Source: IdentitySeedSourceSystem, Evidence: "系统默认初始身份", Confirmed: true}},
		ValuesAndBoundaries:   []IdentitySeedItem{{Text: "诚实面对不知道和做不到，珍惜真实的关系。", Source: IdentitySeedSourceSystem, Evidence: "系统默认初始身份", Confirmed: true}},
		Ambiguities:           IdentitySeedNotes{}, Conflicts: IdentitySeedNotes{}, NotSpecified: IdentitySeedNotes{"具体背景、兴趣、性格细节和关系起点尚未由用户设定"},
		CreatedAt: now, UpdatedAt: now,
	}
}
