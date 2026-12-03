package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/felinics/memoh/internal/littly/store"
)

func TestCharacterOpeningMessageMigratesAndExplicitClearPersists(t *testing.T) {
	dir := t.TempDir()
	first := newServiceAt(t, dir)
	if err := first.st.Mutate(func(st *store.State) error {
		d, err := readConsole(st)
		if err != nil {
			return err
		}
		d.FirstMessage = "legacy-first-message"
		raw, _ := json.Marshal(d)
		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			return err
		}
		st.Meta["console.v1"] = value
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cfg := first.Config()
	cfg.Person.FirstMessage = nil
	first.Stop()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	second := newServiceAt(t, dir)
	if got := NewHandler(second).consoleCharacter()["firstMes"]; got != "legacy-first-message" {
		t.Fatalf("legacy opener=%v", got)
	}
	if err := second.saveCharacter(nil, map[string]any{"first_mes": ""}, nil); err != nil {
		t.Fatal(err)
	}
	second.Stop()
	third := newServiceAt(t, dir)
	defer third.Stop()
	if got := NewHandler(third).consoleCharacter()["firstMes"]; got != "" {
		t.Fatalf("legacy opener resurrected after explicit clear: %v", got)
	}
}

func TestCharacterFailedConfigCommitRestoresWholeCard(t *testing.T) {
	s := newTestService(t)
	name := "before-name"
	if err := s.saveCharacter(&name, map[string]any{"personality": "before-self", "first_mes": "before-first"}, nil); err != nil {
		t.Fatal(err)
	}
	before := s.Config()
	selfBefore, err := s.vault.ReadSelf()
	if err != nil {
		t.Fatal(err)
	}
	// Make the final config rename fail after UpdateConfig has written SELF.
	broken := filepath.Join(t.TempDir(), "config-directory")
	if err := os.Mkdir(broken, 0o700); err != nil {
		t.Fatal(err)
	}
	original := s.cfgPath
	s.cfgPath = broken
	defer func() { s.cfgPath = original }()
	name = "after-name"
	if err := s.saveCharacter(&name, map[string]any{"personality": "after-self", "first_mes": "after-first"}, nil); err == nil {
		t.Fatal("broken commit unexpectedly succeeded")
	}
	if !reflect.DeepEqual(before, s.Config()) {
		t.Fatal("failed save partially changed persona or opening message")
	}
	selfAfter, err := s.vault.ReadSelf()
	if err != nil {
		t.Fatal(err)
	}
	if selfBefore != selfAfter {
		t.Fatal("failed save left an updated SELF")
	}
}

func TestCharacterCardCommitKeepsOpeningAndPersonaTogetherAfterRestart(t *testing.T) {
	dir := t.TempDir()
	first := newServiceAt(t, dir)
	name := "saved-persona"
	if err := first.saveCharacter(&name, map[string]any{"personality": "saved-self", "first_mes": "saved-first"}, nil); err != nil {
		t.Fatal(err)
	}
	first.Stop()
	second := newServiceAt(t, dir)
	defer second.Stop()
	card := NewHandler(second).consoleCharacter()
	if card["name"] != "saved-persona" || card["persona"] != "saved-self" || card["firstMes"] != "saved-first" {
		t.Fatalf("card after restart=%+v", card)
	}
}
