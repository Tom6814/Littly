package archtest

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	specHeadingPattern  = regexp.MustCompile(`^#{2,3} §([0-9]+(?:\.[0-9]+)?)`)
	specCitationPattern = regexp.MustCompile(`SPEC §([0-9]+(?:\.[0-9]+)?)(?:-§?([0-9]+(?:\.[0-9]+)?))?`)
)

func TestSpecCitationsResolve(t *testing.T) {
	root := repoRoot(t)
	sections := readSpecSections(t, root)
	citations := map[string][]string{}
	for _, base := range []string{"internal/littly", "cmd/littly-v3", "cmd/littly-v3-migrate"} {
		err := filepath.WalkDir(filepath.Join(root, base), func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			raw, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			rel, _ := filepath.Rel(root, path)
			for _, match := range specCitationPattern.FindAllStringSubmatch(string(raw), -1) {
				citations[match[1]] = append(citations[match[1]], rel)
				if match[2] != "" {
					citations[match[2]] = append(citations[match[2]], rel)
				}
			}
			return nil
		})
		if err != nil && !os.IsNotExist(err) {
			t.Fatalf("scan citations under %s: %v", base, err)
		}
	}
	if len(citations) == 0 {
		t.Fatal("no SPEC citations found; implementation is drifting from the normative spec")
	}
	for section, files := range citations {
		if !sections[section] {
			t.Fatalf("SPEC §%s cited by %v does not exist in SPEC.md", section, files)
		}
	}
}

func TestSpecMapCoversImplementedCoreSections(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "docs/v3/spec-map.md"))
	if err != nil {
		t.Fatalf("read spec map: %v", err)
	}
	text := string(raw)
	for _, section := range []string{"§2", "§3", "§4", "§5", "§7", "§8", "§9", "§10", "§11", "§12", "§17", "§18"} {
		if !strings.Contains(text, section) {
			t.Fatalf("spec map missing implemented section %s", section)
		}
	}
}

func readSpecSections(t *testing.T, root string) map[string]bool {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, "SPEC.md"))
	if err != nil {
		t.Fatalf("read SPEC.md: %v", err)
	}
	sections := map[string]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		match := specHeadingPattern.FindStringSubmatch(line)
		if len(match) == 2 {
			sections[match[1]] = true
		}
	}
	if !sections["1"] {
		t.Fatal("SPEC.md has no numbered sections")
	}
	return sections
}
