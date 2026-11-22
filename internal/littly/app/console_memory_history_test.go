package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func TestConsoleMemoryTombstoneEditRestore(t *testing.T) {
	s := newTestService(t)
	m, err := s.addMemory(store.Memory{Title: "remember", Body: "original", Domain: "life", Kind: "episodic", Importance: 2, Visibility: "relationship", VisibilityPeopleID: "owner", PeopleIDs: []string{"owner"}, EventTime: nowUTC()})
	if err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	NewHandler(s).RegisterConsole(e)
	code, out := consoleTestRequest(t, e, "PUT", "memory/entries/"+m.ID, `{"content":"updated","tags":["proof"],"importance":4}`)
	if code != 200 {
		t.Fatal(code, out)
	}
	code, out = consoleTestRequest(t, e, "GET", "memory/entries/"+m.ID, "")
	entry := out["entry"].(map[string]any)
	if entry["body"] != "updated" || entry["importance"] != float64(4) || entry["tags"].([]any)[0] != "proof" {
		t.Fatal(entry)
	}
	code, out = consoleTestRequest(t, e, "PUT", "memory/entries/"+m.ID, `{"invalid":true,"reason":"corrected fact"}`)
	if code != 200 {
		t.Fatal(code, out)
	}
	if len(s.st.Snapshot().Memories) != 0 {
		t.Fatal("invalidated entry remains retrievable")
	}
	code, out = consoleTestRequest(t, e, "GET", "memory/entries/"+m.ID, "")
	entry = out["entry"].(map[string]any)
	if code != 200 || entry["valid"] != false || entry["tombstone"] != true || entry["body"] != "updated" {
		t.Fatal(code, entry)
	}
	_, out = consoleTestRequest(t, e, "GET", "memory/entries?domain=history", "")
	if len(out["entries"].([]any)) != 1 {
		t.Fatal(out)
	}
	_, out = consoleTestRequest(t, e, "GET", "memories?includeDeleted=true", "")
	if out["memories"].([]any)[0].(map[string]any)["deleted"] != true {
		t.Fatal(out)
	}
	code, out = consoleTestRequest(t, e, "POST", "memories/"+m.ID+"/restore", `{}`)
	if code != 200 {
		t.Fatal(code, out)
	}
	st := s.st.Snapshot()
	if len(st.Memories) != 1 || st.Memories[0].Importance != 4 {
		t.Fatal(st.Memories)
	}
	vaultPath := filepath.FromSlash(st.Memories[0].VaultPath)
	if !filepath.IsAbs(vaultPath) {
		vaultPath = filepath.Join(s.vault.Dir(), vaultPath)
	}
	b, err := os.ReadFile(vaultPath)
	if err != nil || len(b) == 0 {
		t.Fatal("restored vault file", err)
	}
	code, _ = consoleTestRequest(t, e, "POST", "memories/"+m.ID+"/restore", `{}`)
	if code != 409 {
		t.Fatal("duplicate restore", code)
	}
	raw, _ := json.Marshal(st.Meta["console.memory_history"])
	if string(raw) != "{}" {
		t.Fatal(string(raw))
	}
}
