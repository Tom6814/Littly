package app

import (
	"strings"
	"testing"

	"github.com/felinics/memoh/internal/littly/store"
)

func TestWorldbookPositionsAndBudget(t *testing.T) {
	s := newTestService(t)
	if err := NewHandler(s).mutateConsole(func(d *consoleState, _ *store.State) error {
		d.WorldEntries = []consoleWorldEntry{{ID: "before", Enabled: true, Constant: true, Priority: 10, Position: "before", Content: "before-entry"}, {ID: "after", Enabled: true, Constant: true, Priority: 5, Position: "after", Content: "after-entry"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	prompt := s.PromptForTurn(s.PreviewContext(scopeForChat(OwnerID, OwnerID, "web", "web:owner", "private")), nil, "query", "")
	before := strings.Index(prompt, "before-entry")
	self := strings.Index(prompt, "<self>")
	bound := strings.Index(prompt, "</boundaries>")
	after := strings.Index(prompt, "after-entry")
	if !(before >= 0 && before < self && bound >= 0 && after > bound) {
		t.Fatalf("world layers order before=%d self=%d bound=%d after=%d", before, self, bound, after)
	}
}
func TestWorldbookInjectionBudget(t *testing.T) {
	s := newTestService(t)
	if err := NewHandler(s).mutateConsole(func(d *consoleState, _ *store.State) error {
		d.WorldEntries = []consoleWorldEntry{{ID: "huge", Enabled: true, Constant: true, Position: "after", Content: strings.Repeat("x", 12000)}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_, after := s.ConsoleWorldLayers(worldScope{Current: "query", Focus: "query"})
	if len([]rune(after)) > 3000 {
		t.Fatalf("budget exceeded: %d", len([]rune(after)))
	}
}
