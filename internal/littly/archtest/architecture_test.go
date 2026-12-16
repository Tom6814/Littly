package archtest

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

const modulePrefix = "github.com/tom6814/littly/"

func TestKernelHasNoLittlyDependency(t *testing.T) {
	imports := packageImports(t, "internal/littly/kernel")
	for _, imported := range imports {
		if strings.HasPrefix(imported, modulePrefix+"internal/littly") {
			t.Fatalf("kernel must stay dependency-free inside Littly; imports %s", imported)
		}
	}
}

func TestV3DomainDoesNotImportOutsideDomain(t *testing.T) {
	for _, pkg := range []string{"life", "brain", "memory", "persona", "social", "tools", "acp"} {
		for _, imported := range packageImports(t, "internal/littly/"+pkg) {
			if strings.HasPrefix(imported, modulePrefix+"internal/") && !strings.HasPrefix(imported, modulePrefix+"internal/littly/") {
				t.Fatalf("%s imported package outside the independent Littly domain: %s", pkg, imported)
			}
		}
	}
}

func TestCurrentTreeHasNoLegacyPlatformIdentity(t *testing.T) {
	root := repoRoot(t)
	var files []string
	for _, rel := range []string{"cmd", "docs", "internal", "littly-ui/src", ".github"} {
		base := filepath.Join(root, filepath.FromSlash(rel))
		if err := filepath.WalkDir(base, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			files = append(files, path)
			return nil
		}); err != nil {
			t.Fatalf("walk %s: %v", base, err)
		}
	}
	for _, rel := range []string{"README.md", "SPEC.md", "AGENTS.md", "NOTICE", "go.mod", "go.sum", ".gitignore", "littly-ui/package.json", "littly-ui/pnpm-lock.yaml", "littly-ui/index.html", "littly-ui/vite.config.ts", "littly-ui/tsconfig.json"} {
		files = append(files, filepath.Join(root, filepath.FromSlash(rel)))
	}
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		lower := strings.ToLower(string(raw))
		for _, forbidden := range []string{"me" + "moh", "fel" + "inics"} {
			if strings.Contains(lower, forbidden) {
				rel, _ := filepath.Rel(root, path)
				t.Fatalf("%s still contains legacy platform identity marker %q", rel, forbidden)
			}
		}
	}
}

func TestV3DomainDependencyDirection(t *testing.T) {
	allowed := map[string][]string{
		"life":    {"internal/littly/kernel", "internal/littly/store", "internal/littly/memory", "internal/littly/persona", "internal/littly/brain"},
		"brain":   {"internal/littly/kernel", "internal/littly/store", "internal/littly/memory", "internal/littly/persona", "internal/littly/tools"},
		"persona": {"internal/littly/kernel", "internal/littly/store", "internal/littly/storeutil"},
		"social":  {"internal/littly/kernel", "internal/littly/store", "internal/littly/storeutil"},
		"memory":  {"internal/littly/kernel", "internal/littly/store", "internal/littly/storeutil"},
		"tools":   {"internal/littly/kernel", "internal/littly/store"},
		"acp":     {"internal/littly/kernel", "internal/littly/store"},
	}
	for pkg, allowedPrefixes := range allowed {
		for _, imported := range packageImports(t, "internal/littly/"+pkg) {
			if !strings.HasPrefix(imported, modulePrefix+"internal/littly") {
				continue
			}
			ok := false
			for _, prefix := range allowedPrefixes {
				if packageWithin(imported, modulePrefix+prefix) {
					ok = true
					break
				}
			}
			if !ok {
				t.Fatalf("%s imports disallowed Littly package %s", pkg, imported)
			}
		}
	}
}

func TestDomainLogicDoesNotReadWallClockDirectly(t *testing.T) {
	root := repoRoot(t)
	for _, pkg := range []string{"life", "brain", "memory", "persona", "social", "tools", "acp"} {
		dir := filepath.Join(root, "internal", "littly", pkg)
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read %s: %v", dir, err)
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			for _, forbidden := range []string{"time.Now(", "time.Sleep("} {
				if strings.Contains(string(raw), forbidden) {
					t.Fatalf("%s uses %s directly; inject kernel.Clock instead", path, forbidden)
				}
			}
		}
	}
}

func TestStoreDoesNotImportUpperLayers(t *testing.T) {
	for _, imported := range packageImports(t, "internal/littly/store") {
		if strings.HasPrefix(imported, modulePrefix+"internal/") {
			t.Fatalf("store must stay below Littly domain layers; imports %s", imported)
		}
	}
}

func TestSourceEventsHaveNoCoveringWrite(t *testing.T) {
	root := repoRoot(t)
	for _, name := range []string{"sqlite_eventstore.go", "postgres_eventstore.go"} {
		path := filepath.Join(root, "internal", "littly", "store", name)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(raw)
		if strings.Contains(text, "UPDATE v3_source_events") {
			t.Fatalf("%s mutates v3_source_events; append revisions instead", path)
		}
		start := strings.Index(text, "INSERT INTO v3_source_events")
		if start < 0 {
			t.Fatalf("%s does not contain the source-event insert", path)
		}
		end := strings.Index(text[start:], "return err")
		if end < 0 {
			t.Fatalf("%s source-event insert is not bounded as expected", path)
		}
		insert := text[start : start+end]
		if strings.Contains(insert, "ON CONFLICT") {
			t.Fatalf("%s source-event insert uses upsert semantics", path)
		}
	}
}

func packageWithin(imported, prefix string) bool {
	return imported == prefix || strings.HasPrefix(imported, prefix+"/")
}

func packageImports(t *testing.T, rel string) []string {
	t.Helper()
	root := repoRoot(t)
	dir := filepath.Join(root, filepath.FromSlash(rel))
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	seen := map[string]bool{}
	var out []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		parsed, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, spec := range parsed.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatalf("unquote import in %s: %v", path, err)
			}
			if !seen[imported] {
				seen[imported] = true
				out = append(out, imported)
			}
		}
	}
	return out
}

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}
