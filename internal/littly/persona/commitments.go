package persona

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"time"
)

// CommitmentCandidate is a conservative deterministic extraction from one
// assistant message. It is intentionally incomplete: missing a vague promise
// is safer than inventing obligations she did not clearly make.
type CommitmentCandidate struct {
	Text    string
	DueText string
	DueAt   time.Time
}

var commitmentMarkers = []string{
	"我会", "我来", "我明天", "我稍后", "我回头", "我晚点", "我记得提醒", "提醒你",
}

func ExtractCommitments(text string, now time.Time) []CommitmentCandidate {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	segments := splitUtterances(text)
	out := []CommitmentCandidate{}
	seen := map[string]bool{}
	for _, segment := range segments {
		segment = strings.TrimSpace(segment)
		if segment == "" {
			continue
		}
		matched := false
		for _, marker := range commitmentMarkers {
			if strings.Contains(segment, marker) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		candidate := CommitmentCandidate{Text: trimCommitment(segment)}
		switch {
		case strings.Contains(segment, "明天"):
			candidate.DueText = "明天"
			candidate.DueAt = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, 1)
		case strings.Contains(segment, "稍后"):
			candidate.DueText = "稍后"
		case strings.Contains(segment, "回头"):
			candidate.DueText = "回头"
		case strings.Contains(segment, "晚点"):
			candidate.DueText = "晚点"
		}
		if candidate.DueText == "" && !hasConcreteAction(segment) {
			continue
		}
		key := candidate.Text + "|" + candidate.DueText
		if candidate.Text != "" && !seen[key] {
			seen[key] = true
			out = append(out, candidate)
		}
	}
	return out
}

func splitUtterances(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool {
		switch r {
		case '\n', '。', '！', '？', '!', '?', ';', '；':
			return true
		default:
			return false
		}
	})
}

func trimCommitment(text string) string {
	text = strings.TrimSpace(text)
	text = strings.Trim(text, "，,、 ")
	if len([]rune(text)) > 80 {
		runes := []rune(text)
		text = string(runes[:80])
	}
	return text
}

func CommitmentGoalID(sourceEventID, text string) string {
	sum := sha256.Sum256([]byte(sourceEventID + "\x00" + text))
	return fmt.Sprintf("goal_%x", sum[:12])
}

// hasConcreteAction keeps acknowledgements such as “我会记住的” out of the
// actionable commitment ledger when they carry no time or task. Remembering is
// handled by memory consolidation; goals exist for things she must later do.
func hasConcreteAction(text string) bool {
	for _, marker := range []string{"提醒", "帮你", "帮你看看", "看看", "查", "写", "发", "做", "整理", "回顾"} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}
