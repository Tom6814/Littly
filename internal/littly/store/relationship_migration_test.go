package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestLegacyMetaStructuresAreAdopted
// Positions and profile items used to live in Meta as untyped maps. A state
// written by an earlier build must load into the typed fields, not be lost.
func TestLegacyMetaStructuresAreAdopted(t *testing.T) {
	dir := t.TempDir()
	legacy := map[string]any{
		"schema": SchemaVersion,
		"meta": map[string]any{
			"relationship_focus": []any{map[string]any{
				"agent_id": "self", "person_id": "p1", "category": "priority",
				"state": "active", "selection_origin": "manual", "locked": true,
				"revision": 3, "selected_at": "2026-11-01T10:00:00Z",
				"rationale": "常一起聊", "rationale_evidence_ids": []any{"e1", "e2"},
			}},
			"profile_items": []any{map[string]any{
				"id": "pf_1", "person_id": "p1", "attribute": "nickname",
				"value": "阿荔", "source": "user_profile", "confidence": "certain",
				"status": "active", "revision": 2,
				"created_at": "2026-11-01T10:00:00Z", "updated_at": "2026-11-02T10:00:00Z",
			}},
			"keep_me": "unknown keys stay",
		},
	}
	b, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := s.Snapshot()
	if len(snapshot.RelationshipFocus) != 1 {
		t.Fatalf("positions not adopted: %+v", snapshot.RelationshipFocus)
	}
	f := snapshot.RelationshipFocus[0]
	if f.PersonID != "p1" || !f.Locked || f.Revision != 3 || len(f.EvidenceIDs) != 2 {
		t.Fatalf("position lost fields: %+v", f)
	}
	if f.SelectedAt.IsZero() {
		t.Fatal("position lost its timestamp")
	}
	if len(snapshot.ProfileItems) != 1 {
		t.Fatalf("profile items not adopted: %+v", snapshot.ProfileItems)
	}
	item := snapshot.ProfileItems[0]
	if item.Attribute != "nickname" || item.Value != "阿荔" || item.Confidence != ProfileCertain {
		t.Fatalf("profile item lost fields: %+v", item)
	}
	// The migrated keys are gone; unrelated keys are untouched.
	if _, ok := snapshot.Meta["relationship_focus"]; ok {
		t.Fatal("migrated key left behind")
	}
	if snapshot.Meta["keep_me"] != "unknown keys stay" {
		t.Fatal("an unrelated meta key was dropped")
	}
}

// TestMigrationIsIdempotent
// Loading twice must not duplicate the adopted rows.
func TestMigrationIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"schema":1,"meta":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Mutate(func(st *State) error {
		st.RelationshipFocus = append(st.RelationshipFocus, RelationshipFocus{
			AgentID: "self", PersonID: "p1", Category: FocusPriority, State: FocusActive,
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(reopened.Snapshot().RelationshipFocus); got != 1 {
		t.Fatalf("typed rows duplicated on reload: %d", got)
	}
}
