package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func TestMemoryACLSeparatesSelfOwnerContactAndGroup(t *testing.T) {
	s := newTestService(t)
	for _, m := range []store.Memory{
		{ID: "pub", Title: "public note", Body: "PUBLIC", Visibility: "public", Importance: 3},
		{ID: "priv", Title: "private note", Body: "PRIVATE", Visibility: "private", Importance: 4},
		{ID: "alice", Title: "alice note", Body: "ALICE", Visibility: "relationship", VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"}, Importance: 3},
		{ID: "bob", Title: "bob note", Body: "BOB", Visibility: "relationship", VisibilityPeopleID: "bob", PeopleIDs: []string{"bob"}, Importance: 3},
	} {
		if _, err := s.addMemory(m); err != nil {
			t.Fatal(err)
		}
	}
	ids := func(ms []store.Memory) map[string]bool {
		out := map[string]bool{}
		for _, m := range ms {
			out[m.ID] = true
		}
		return out
	}
	self := ids(s.retrieveMemories("note", AgentSelfID, 10))
	for _, id := range []string{"pub", "priv", "alice", "bob"} {
		if !self[id] {
			t.Fatalf("self viewer missing %s", id)
		}
	}
	owner := ids(s.retrieveMemories("note", OwnerID, 10))
	if !owner["pub"] || owner["priv"] || owner["alice"] || owner["bob"] {
		t.Fatalf("owner external ACL wrong: %+v", owner)
	}
	alice := ids(s.retrieveMemories("note", "alice", 10))
	if !alice["pub"] || !alice["alice"] || alice["priv"] || alice["bob"] {
		t.Fatalf("alice ACL wrong: %+v", alice)
	}
	group := ids(s.retrieveMemories("note", "", 10))
	if !group["pub"] || group["priv"] || group["alice"] || group["bob"] {
		t.Fatalf("group ACL wrong: %+v", group)
	}
	// The scoped API must behave the same as the legacy wrapper.
	scoped, err := s.memoriesForScope(context.Background(), "note", time.Time{}, time.Time{}, TurnScope{AudienceID: "", ConversationType: "group"}.Viewer(), 10)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(scoped); !got["pub"] || got["priv"] || got["alice"] || got["bob"] {
		t.Fatalf("scoped group ACL wrong: %+v", got)
	}
}

func TestMemoryVersionsAndCorrectionKeepHistory(t *testing.T) {
	s := newTestService(t)
	m, err := s.addMemory(store.Memory{Title: "v1", Body: "one", Domain: "life", Visibility: "relationship", VisibilityPeopleID: "owner", PeopleIDs: []string{"owner"}, EventTime: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithMemoryViewer(context.Background(), "owner")
	if _, err := s.MemoryUpdate(ctx, m.ID, "v2", "two"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MemoryUpdate(ctx, m.ID, "v3", "three"); err != nil {
		t.Fatal(err)
	}
	versions, err := s.MemoryVersions(m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) < 2 {
		t.Fatalf("versions not archived: %+v", versions)
	}
	sawOld := false
	for _, v := range versions {
		if v.Title == "v1" || v.Title == "v2" {
			sawOld = true
		}
	}
	if !sawOld {
		t.Fatalf("old revisions lost: %+v", versions)
	}
	var current store.Memory
	for _, x := range s.st.Snapshot().Memories {
		if x.ID == m.ID {
			current = x
		}
	}
	if current.Version < 3 || current.Status != "active" {
		t.Fatalf("edit did not version: %+v", current)
	}
	newID, err := s.correctMemory(m.ID, "corrected", "new truth", "事实更正")
	if err != nil {
		t.Fatal(err)
	}
	var old, fresh store.Memory
	for _, x := range s.st.Snapshot().Memories {
		switch x.ID {
		case m.ID:
			old = x
		case newID:
			fresh = x
		}
	}
	if old.Status != "superseded" || old.SupersededBy != newID {
		t.Fatalf("old fact not superseded: %+v", old)
	}
	if fresh.Status != "active" || !contains(fresh.DerivedFrom, m.ID) {
		t.Fatalf("correction lost provenance: %+v", fresh)
	}
	if hits := s.retrieveMemories("corrected", AgentSelfID, 10); len(hits) != 1 || hits[0].ID != newID {
		t.Fatalf("superseded fact still retrieved: %+v", hits)
	}
}

func TestExplicitRememberUsesLongTermMemoryNotWhisper(t *testing.T) {
	s := newTestService(t)
	scope := scopeForChat(OwnerID, OwnerID, "web", "web:owner", "private")
	if _, err := s.execToolScope(context.Background(), "memory_submit", `{"intent":"remember","title":"生日","body":"主人说记住：他的生日是 3 月 2 日","domain":"knowledge","importance":4}`, &scope); err != nil {
		t.Fatal(err)
	}
	var found store.Memory
	for _, m := range s.st.Snapshot().Memories {
		if m.Title == "生日" {
			found = m
		}
	}
	if found.ID == "" || found.Assertion != "user_statement" || found.Source != "explicit_remember" {
		t.Fatalf("remember did not use long-term memory: %+v", found)
	}
	if entries, _, _ := s.ListWhispers(10, 0, "生日"); len(entries) != 0 {
		t.Fatal("explicit remember leaked into whispers")
	}
}

func TestConflictingFactsAreRecordedNotOverwritten(t *testing.T) {
	s := newTestService(t)
	first, err := s.addMemory(store.Memory{Title: "地点", Body: "在城南", Domain: "life", Visibility: "private", SourceIDs: []string{"msg1"}, SourceVersion: "v1", EventTime: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.addMemory(store.Memory{Title: "地点", Body: "在城北", Domain: "life", Visibility: "private", SourceIDs: []string{"msg1"}, SourceVersion: "v1", EventTime: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if !contains(second.ConflictWith, first.ID) {
		t.Fatalf("conflict not recorded: %+v", second)
	}
	var a, b store.Memory
	for _, m := range s.st.Snapshot().Memories {
		switch m.ID {
		case first.ID:
			a = m
		case second.ID:
			b = m
		}
	}
	if a.Body != "在城南" || b.Body != "在城北" {
		t.Fatal("silent overwrite of a conflicting fact")
	}
}

func TestRestoredMemoryIsNotDeletedAgainOnRebuild(t *testing.T) {
	s := newTestService(t)
	m, err := s.addMemory(store.Memory{Title: "returning", Body: "body", Domain: "life", Visibility: "relationship", VisibilityPeopleID: "owner", PeopleIDs: []string{"owner"}, EventTime: nowUTC()})
	if err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	NewHandler(s).RegisterConsole(e)
	if code, out := consoleTestRequest(t, e, "PUT", "memory/entries/"+m.ID, `{"invalid":true,"reason":"test"}`); code != 200 {
		t.Fatal(code, out)
	}
	if err := s.RebuildMemoryIndex(); err != nil {
		t.Fatal(err)
	}
	if len(s.st.Snapshot().Memories) != 0 {
		t.Fatal("deleted memory resurrected")
	}
	if code, out := consoleTestRequest(t, e, "POST", "memories/"+m.ID+"/restore", `{}`); code != 200 {
		t.Fatal(code, out)
	}
	tomb := filepath.FromSlash(m.VaultPath) + ".deleted"
	if _, err := os.Stat(tomb); !os.IsNotExist(err) {
		t.Fatalf("restore left a stale tombstone: %v", err)
	}
	if err := s.RebuildMemoryIndex(); err != nil {
		t.Fatal(err)
	}
	if got := s.st.Snapshot().Memories; len(got) != 1 || got[0].ID != m.ID {
		t.Fatalf("restored memory lost on restart rebuild: %+v", got)
	}
}

func TestMessageInvalidationDropsDerivedState(t *testing.T) {
	s := newTestService(t)
	msg := store.Message{ID: "msg1", PeopleID: "alice", ConversationID: "c1", Channel: "web", Role: "user", Content: "changed later"}
	if _, err := s.st.AppendMessage(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	m, err := s.addMemory(store.Memory{Title: "derived", Body: "from message", Visibility: "relationship", VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"}, SourceIDs: []string{msg.ID}, Source: "dream:" + msg.ID, EventTime: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	key := historySummaryKey(msg.PeopleID, msg.ConversationID)
	if err := s.st.Mutate(func(st *store.State) error {
		st.Meta[key] = map[string]any{"text": "stale summary"}
		st.Meta["dream_processed"] = []any{msg.ID}
		st.Meta["dream_sources"] = map[string]any{msg.ID: "oldhash"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.invalidateMessages([]string{msg.ID}, "message_deleted"); err != nil {
		t.Fatal(err)
	}
	st := s.st.Snapshot()
	for _, x := range st.Memories {
		if x.ID == m.ID && x.Status != "invalidated" {
			t.Fatalf("derived memory not invalidated: %+v", x)
		}
	}
	if _, ok := st.Meta[key]; ok {
		t.Fatal("stale history summary survived")
	}
	if sources, _ := st.Meta["dream_sources"].(map[string]any); len(sources) != 0 {
		t.Fatalf("dream source checkpoint survived: %+v", sources)
	}
	if done, _ := st.Meta["dream_processed"].([]any); len(done) != 0 {
		t.Fatalf("dream processed marker survived: %+v", done)
	}
	if st.Meta["derived.self_stale"] == true {
		t.Fatal("SELF was not rebuilt after invalidation")
	}
	if self, _ := s.vault.ReadSelf(); strings.Contains(self, "derived") {
		t.Fatalf("invalidated relationship title leaked into SELF: %q", self)
	}
	people, _ := st.Meta["derived.stale.people"].(map[string]any)
	if _, ok := people["alice"]; ok {
		t.Fatalf("processed person stale marker remained: %+v", people)
	}
}

func TestRetrievalNoEvidenceAndACLBeforeLimit(t *testing.T) {
	s := newTestService(t)
	if _, err := s.addMemory(store.Memory{ID: "private-high", Title: "PRIVATE_HIGH", Body: "unrelated", Visibility: "private", Importance: 5, EventTime: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.addMemory(store.Memory{ID: "public-low", Title: "PUBLIC_LOW", Body: "unrelated", Visibility: "public", Importance: 1, EventTime: time.Now()}); err != nil {
		t.Fatal(err)
	}
	got := s.retrieveMemories("unrelated", OwnerID, 1)
	if len(got) != 1 || got[0].ID != "public-low" {
		t.Fatalf("ACL was applied after truncation: %+v", got)
	}
	empty := s.retrieveMemories("nothing matches this query zzz", OwnerID, 10)
	if len(empty) != 0 {
		t.Fatalf("unexpected evidence: %+v", empty)
	}
	prompt := s.PromptForTurn(s.PreviewContext(scopeForChat(OwnerID, OwnerID, "web", "web:owner", "private")), empty, "nothing matches this query zzz", "")
	if !strings.Contains(prompt, "没有想起相关的旧事") || !strings.Contains(prompt, "想不起来就说想不起来") {
		t.Fatal("prompt does not handle insufficient evidence")
	}
}

func TestStartupScrubsRelationshipTitlesFromSelf(t *testing.T) {
	s := newTestService(t)
	if _, err := s.addMemory(store.Memory{Title: "ALICE_SECRET_TITLE", Body: "private detail", Visibility: "relationship", VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"}, EventTime: time.Now()}); err != nil {
		t.Fatal(err)
	}
	leaked := "# SELF\n\n我是小璃。\n\n## 最近的变化\n\n- 2026-11-15 ALICE_SECRET_TITLE\n"
	if err := s.vault.WriteSelf(leaked); err != nil {
		t.Fatal(err)
	}
	if err := s.RebuildMemoryIndex(); err != nil {
		t.Fatal(err)
	}
	self, err := s.vault.ReadSelf()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(self, "ALICE_SECRET_TITLE") {
		t.Fatalf("legacy SELF leak survived startup: %q", self)
	}
}

func TestPersonNotesAreClearedWhenEvidenceDisappears(t *testing.T) {
	s := newTestService(t)
	p, err := s.EnsureContact("telegram", "p-notes", "Nina")
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.addMemory(store.Memory{Title: "Nina 的近况", Body: "她最近在学陶艺", Visibility: "relationship", VisibilityPeopleID: p.ID, PeopleIDs: []string{p.ID}, EventTime: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.refreshPersonNotes(p.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.st.GetPerson(p.ID); got.Notes == "" {
		t.Fatal("notes not derived")
	}
	if err := s.invalidateMessages([]string{"source-that-does-not-exist"}, "test"); err != nil {
		t.Fatal(err)
	}
	// Directly invalidate the source memory, then rebuild the derived note.
	if err := s.persistMemory(func() store.Memory {
		m.Status = "invalidated"
		m.UpdatedAt = nowUTC()
		return m
	}(), false, func(current *store.State) error {
		for i := range current.Memories {
			if current.Memories[i].ID == m.ID {
				current.Memories[i] = m
				return nil
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.refreshPersonNotes(p.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.st.GetPerson(p.ID); got.Notes != "" {
		t.Fatalf("stale note survived invalidated evidence: %q", got.Notes)
	}
}

func TestNaturalPromptDoesNotExposeGovernanceFields(t *testing.T) {
	s := newTestService(t)
	if _, err := s.addMemory(store.Memory{Title: "旧事", Body: "去年一起看过海", Visibility: "relationship", VisibilityPeopleID: OwnerID, PeopleIDs: []string{OwnerID}, SourceIDs: []string{"msg"}, EventTime: time.Now()}); err != nil {
		t.Fatal(err)
	}
	memories := s.retrieveMemories("海", OwnerID, 8)
	prompt := s.PromptForTurn(s.PreviewContext(scopeForChat(OwnerID, OwnerID, "web", "web:owner", "private")), memories, "还记得海吗", "我：还记得海吗")
	for _, term := range []string{"来源", "置信度", "权限", "visibility", "assertion", "ACL", "memory_id", "source_ids"} {
		if containsTerm(prompt, term) {
			t.Fatalf("governance term %q leaked into the natural prompt:\n%s", term, prompt)
		}
	}
	if !containsTerm(prompt, "去年一起看过海") {
		t.Fatal("relevant memory missing from prompt")
	}
}

func containsTerm(haystack, needle string) bool {
	return len(needle) > 0 && (len(haystack) >= len(needle)) && (func() bool {
		for i := 0; i+len(needle) <= len(haystack); i++ {
			if haystack[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	})()
}
