package persona

import (
	"fmt"
	"strings"
)

const (
	SelfSectionStable     = "stable"
	SelfSectionRecent     = "recent"
	SelfSectionContextual = "contextual"
)

var selfSectionHeadings = map[string]string{
	SelfSectionStable:     "## 稳定自我理解",
	SelfSectionRecent:     "## 近期倾向",
	SelfSectionContextual: "## 关系中的不同表现",
}

var selfSectionOrder = []string{SelfSectionStable, SelfSectionRecent, SelfSectionContextual}

// SelfPatch is a local revision to one semantic area of SELF. It deliberately
// patches Markdown meaning, not a trait database: public/private visibility and
// stable/recent/contextual content nature remain separate dimensions.
type SelfPatch struct {
	Section   string `json:"section"`
	Operation string `json:"operation"` // replace or remove
	Content   string `json:"content,omitempty"`
	Reason    string `json:"reason"`
}

func ValidateSelfPatch(patch SelfPatch) error {
	switch patch.Section {
	case SelfSectionStable, SelfSectionRecent, SelfSectionContextual:
	default:
		return fmt.Errorf("self patch section %q is invalid", patch.Section)
	}
	switch patch.Operation {
	case "replace":
		if strings.TrimSpace(patch.Content) == "" {
			return fmt.Errorf("self patch replacement content is required")
		}
	case "remove":
		if strings.TrimSpace(patch.Content) != "" {
			return fmt.Errorf("self patch remove must not carry replacement content")
		}
	default:
		return fmt.Errorf("self patch operation %q is invalid", patch.Operation)
	}
	if strings.TrimSpace(patch.Reason) == "" {
		return fmt.Errorf("self patch reason is required")
	}
	if containsMachineNoise(patch.Content) || containsMachineNoise(patch.Reason) {
		return fmt.Errorf("self patch contains machine language")
	}
	if patch.Operation == "replace" && hasStructuralSelfHeading(patch.Content) {
		return fmt.Errorf("self patch content contains a reserved section heading outside a code block")
	}
	return nil
}

type selfSectionSpan struct {
	key          string
	headingIndex int // -1 for legacy unheaded text treated as stable content
	bodyStart    int
	bodyEnd      int
}

func splitPreservedLines(text string) []string {
	if text == "" {
		return nil
	}
	lines := strings.SplitAfter(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func selfHeadingKey(line string) string {
	trimmed := strings.TrimSpace(line)
	for key, heading := range selfSectionHeadings {
		if trimmed == heading {
			return key
		}
	}
	return ""
}

func isMarkdownFence(line string) bool {
	trimmed := strings.TrimSpace(line)
	return strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")
}

func hasStructuralSelfHeading(text string) bool {
	inFence := false
	for _, line := range strings.Split(text, "\n") {
		if isMarkdownFence(line) {
			inFence = !inFence
			continue
		}
		if !inFence && selfHeadingKey(line) != "" {
			return true
		}
	}
	return false
}

// scanSelfSections finds reserved section headings while ignoring headings in
// fenced code. Lines retain their original bytes, indentation and blank lines;
// patching splices only the target body instead of re-rendering the document.
func scanSelfSections(text string) ([]string, []selfSectionSpan, error) {
	lines := splitPreservedLines(text)
	sections := []selfSectionSpan{}
	seen := map[string]bool{}
	current := -1
	inFence := false
	for index, line := range lines {
		if isMarkdownFence(line) {
			inFence = !inFence
			continue
		}
		key := ""
		if !inFence {
			key = selfHeadingKey(line)
		}
		if key == "" {
			continue
		}
		if seen[key] {
			return nil, nil, fmt.Errorf("self section %q is duplicated", key)
		}
		seen[key] = true
		if current >= 0 {
			sections[current].bodyEnd = index
		}
		sections = append(sections, selfSectionSpan{key: key, headingIndex: index, bodyStart: index + 1, bodyEnd: len(lines)})
		current = len(sections) - 1
	}
	if len(sections) == 0 && len(lines) > 0 {
		// Legacy free text is self-understanding, not a recent habit. Treat it
		// as the stable area without rewriting it merely because a later patch
		// touched another section.
		sections = append(sections, selfSectionSpan{key: SelfSectionStable, headingIndex: -1, bodyStart: 0, bodyEnd: len(lines)})
	}
	return lines, sections, nil
}

func sectionBody(lines []string, span selfSectionSpan) string {
	if span.bodyStart >= span.bodyEnd || span.bodyStart >= len(lines) {
		return ""
	}
	end := span.bodyEnd
	if end > len(lines) {
		end = len(lines)
	}
	return strings.Join(lines[span.bodyStart:end], "")
}

func sectionBodies(text string) (map[string]string, error) {
	lines, sections, err := scanSelfSections(text)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, span := range sections {
		out[span.key] = strings.TrimSpace(sectionBody(lines, span))
	}
	return out, nil
}

func spliceLines(lines []string, start, end int, replacement []string) []string {
	if start < 0 {
		start = 0
	}
	if end < start {
		end = start
	}
	if start > len(lines) {
		start = len(lines)
	}
	if end > len(lines) {
		end = len(lines)
	}
	out := make([]string, 0, len(lines)-(end-start)+len(replacement))
	out = append(out, lines[:start]...)
	out = append(out, replacement...)
	out = append(out, lines[end:]...)
	return out
}

func appendSection(lines []string, section, content string) []string {
	if len(lines) > 0 && !strings.HasSuffix(lines[len(lines)-1], "\n") {
		lines[len(lines)-1] += "\n"
	}
	if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
		lines = append(lines, "\n")
	}
	lines = append(lines, selfSectionHeadings[section]+"\n")
	for _, line := range splitPreservedLines(strings.TrimSpace(content) + "\n") {
		lines = append(lines, line)
	}
	return lines
}

// ApplySelfPatches applies only the named local areas. Unmodified sections are
// spliced back from their original lines, preserving indentation, blank lines,
// code fences and repeated patch runs as closely as the Markdown structure
// allows. Reserved headings in replacement content are structural ambiguity and
// are rejected unless safely inside a fenced code block.
func ApplySelfPatches(base string, patches []SelfPatch) (string, string, error) {
	if len(patches) == 0 {
		return "", "", fmt.Errorf("at least one self patch is required")
	}
	beforeBodies, err := sectionBodies(base)
	if err != nil {
		return "", "", err
	}
	lines, _, err := scanSelfSections(base)
	if err != nil {
		return "", "", err
	}
	for _, patch := range patches {
		if err := ValidateSelfPatch(patch); err != nil {
			return "", "", err
		}
		var sections []selfSectionSpan
		lines, sections, err = scanSelfSections(strings.Join(lines, ""))
		if err != nil {
			return "", "", err
		}
		var target *selfSectionSpan
		for index := range sections {
			if sections[index].key == patch.Section {
				target = &sections[index]
				break
			}
		}
		if target == nil {
			if patch.Operation == "remove" {
				continue
			}
			lines = appendSection(lines, patch.Section, patch.Content)
			continue
		}
		if patch.Operation == "remove" {
			start := target.bodyStart
			if target.headingIndex >= 0 {
				start = target.headingIndex
			}
			lines = spliceLines(lines, start, target.bodyEnd, nil)
			continue
		}
		replacement := splitPreservedLines(strings.TrimSpace(patch.Content) + "\n")
		if target.headingIndex >= 0 {
			lines = spliceLines(lines, target.bodyStart, target.bodyEnd, replacement)
		} else {
			withHeading := append([]string{selfSectionHeadings[patch.Section] + "\n"}, replacement...)
			lines = spliceLines(lines, target.bodyStart, target.bodyEnd, withHeading)
		}
	}
	after := strings.Join(lines, "")
	afterBodies, err := sectionBodies(after)
	if err != nil {
		return "", "", err
	}
	if strings.TrimSpace(after) == "" {
		return "", "", fmt.Errorf("self patch would erase all public self understanding")
	}
	diffs := []string{}
	for _, section := range selfSectionOrder {
		before := beforeBodies[section]
		changed := afterBodies[section]
		if before == changed {
			continue
		}
		diffs = append(diffs, DiffSelfText(before, changed))
	}
	if len(diffs) == 0 {
		return "", "", fmt.Errorf("self patch does not change self understanding")
	}
	return after, strings.Join(diffs, "；"), nil
}
