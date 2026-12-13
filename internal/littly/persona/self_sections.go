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
	return nil
}

func parseSelfSections(text string) map[string]string {
	sections := map[string]string{SelfSectionStable: "", SelfSectionRecent: "", SelfSectionContextual: ""}
	current := SelfSectionStable
	seenHeading := false
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		trimmed := strings.TrimSpace(line)
		matched := ""
		for section, heading := range selfSectionHeadings {
			if trimmed == heading {
				matched = section
				break
			}
		}
		if matched != "" {
			current = matched
			seenHeading = true
			continue
		}
		if trimmed == "" {
			if sections[current] != "" && !strings.HasSuffix(sections[current], "\n\n") {
				sections[current] += "\n"
			}
			continue
		}
		if sections[current] != "" && !strings.HasSuffix(sections[current], "\n") {
			sections[current] += "\n"
		}
		sections[current] += trimmed + "\n"
	}
	for section := range sections {
		sections[section] = strings.TrimSpace(sections[section])
	}
	if !seenHeading && strings.TrimSpace(text) != "" {
		// Legacy free text is self-understanding, not a recent habit. Normalizing
		// it into the stable section prevents a migration from silently rewriting
		// the meaning of existing SELF text.
		sections[SelfSectionStable] = strings.TrimSpace(text)
	}
	return sections
}

func renderSelfSections(sections map[string]string) string {
	parts := []string{}
	for _, section := range selfSectionOrder {
		body := strings.TrimSpace(sections[section])
		if body == "" {
			continue
		}
		parts = append(parts, selfSectionHeadings[section]+"\n"+body)
	}
	return strings.TrimSpace(strings.Join(parts, "\n\n"))
}

// ApplySelfPatches applies only the named local areas. Unmentioned sections
// are preserved byte-for-byte after Markdown normalization, which is the core
// guard against weekly whole-person rewrites.
func ApplySelfPatches(base string, patches []SelfPatch) (string, string, error) {
	if len(patches) == 0 {
		return "", "", fmt.Errorf("at least one self patch is required")
	}
	sections := parseSelfSections(base)
	diffs := []string{}
	for _, patch := range patches {
		if err := ValidateSelfPatch(patch); err != nil {
			return "", "", err
		}
		old := sections[patch.Section]
		if patch.Operation == "remove" {
			if strings.TrimSpace(old) == "" {
				continue
			}
			sections[patch.Section] = ""
			diffs = append(diffs, "移除"+selfSectionHeadings[patch.Section]+"："+old)
			continue
		}
		content := strings.TrimSpace(patch.Content)
		if old == content {
			continue
		}
		sections[patch.Section] = content
		diffs = append(diffs, DiffSelfText(old, content))
	}
	after := renderSelfSections(sections)
	if after == "" {
		return "", "", fmt.Errorf("self patch would erase all public self understanding")
	}
	return after, strings.Join(diffs, "；"), nil
}
