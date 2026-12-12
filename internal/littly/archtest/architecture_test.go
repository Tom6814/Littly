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

const modulePrefix = "github.com/felinics/memoh/"

func TestKernelHasNoLittlyDependency(t *testing.T) {
	imports := packageImports(t, "internal/littly/kernel")
	for _, imported := range imports {
		if strings.HasPrefix(imported, modulePrefix+"internal/littly") {
			t.Fatalf("kernel must stay dependency-free inside Littly; imports %s", imported)
		}
	}
}

func TestLifeDoesNotImportLegacyMemohCore(t *testing.T) {
	forbidden := []string{
		modulePrefix + "internal/agent",
		modulePrefix + "internal/bots",
		modulePrefix + "internal/memory",
		modulePrefix + "internal/session",
		modulePrefix + "internal/workspace",
	}
	for _, imported := range packageImports(t, "internal/littly/life") {
		for _, prefix := range forbidden {
			if strings.HasPrefix(imported, prefix) {
				t.Fatalf("life imported legacy Memoh package %s", imported)
			}
		}
	}
}

func TestLifeOnlyDependsOnKernelInsideLittly(t *testing.T) {
	for _, imported := range packageImports(t, "internal/littly/life") {
		if strings.HasPrefix(imported, modulePrefix+"internal/littly") &&
			!strings.HasPrefix(imported, modulePrefix+"internal/littly/kernel") {
			t.Fatalf("life may only depend on kernel inside Littly; imports %s", imported)
		}
	}
}

func TestLifeDoesNotReadWallClockDirectly(t *testing.T) {
	root := repoRoot(t)
	dir := filepath.Join(root, "internal", "littly", "life")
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

func TestStoreDoesNotImportUpperLayers(t *testing.T) {
	for _, imported := range packageImports(t, "internal/littly/store") {
		if strings.HasPrefix(imported, modulePrefix+"internal/") {
			t.Fatalf("store must stay below Littly domain layers; imports %s", imported)
		}
	}
}

func TestSQLiteSourceEventsHaveNoCoveringWrite(t *testing.T) {
	root := repoRoot(t)
	path := filepath.Join(root, "internal", "littly", "store", "sqlite_eventstore.go")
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
