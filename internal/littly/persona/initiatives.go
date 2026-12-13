package persona

import (
	"crypto/sha256"
	"fmt"
	"strings"
)

// InitiativeCandidate is a conservative extraction of something she wants to
// do for her own reasons. It is not a commitment to another person and it is
// never inferred from a person's instruction: the evidence must be her own
// first-person utterance or inner artifact.
type InitiativeCandidate struct {
	Text string
}

var initiativeMarkers = []string{"我想", "我要", "我打算", "我希望", "我想试试"}

var initiativeActionMarkers = []string{
	"整理", "写", "做", "研究", "学习", "读", "查", "创作", "制作", "维护",
	"改进", "完成", "继续", "开始", "探索", "计划", "复盘", "练习",
}

var otherServiceMarkers = []string{"帮你", "提醒你", "为你", "给你"}

// ExtractSelfInitiatives returns first-person projects expressed in her own
// voice. It deliberately misses vague desires; inventing a project she never
// expressed would be a much worse continuity failure.
func ExtractSelfInitiatives(text string) []InitiativeCandidate {
	segments := splitUtterances(text)
	out := []InitiativeCandidate{}
	seen := map[string]bool{}
	for _, segment := range segments {
		segment = strings.TrimSpace(segment)
		if segment == "" || !containsAny(segment, initiativeMarkers) || !containsAny(segment, initiativeActionMarkers) {
			continue
		}
		// “我想帮你/提醒你……” is social obligation extraction territory, not an
		// autonomous project. Keeping those apart preserves the difference
		// between a promise and a life she chooses for herself.
		if containsAny(segment, otherServiceMarkers) {
			continue
		}
		candidate := trimInitiative(segment)
		if candidate != "" && !seen[candidate] {
			seen[candidate] = true
			out = append(out, InitiativeCandidate{Text: candidate})
		}
	}
	return out
}

func containsAny(text string, markers []string) bool {
	for _, marker := range markers {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func trimInitiative(text string) string {
	text = strings.TrimSpace(strings.Trim(text, "，,、 "))
	runes := []rune(text)
	if len(runes) > 100 {
		text = string(runes[:100])
	}
	return text
}

func SelfInitiativeGoalID(sourceEventID, text string) string {
	sum := sha256.Sum256([]byte("self-initiative\x00" + sourceEventID + "\x00" + text))
	return fmt.Sprintf("goal_%x", sum[:12])
}
