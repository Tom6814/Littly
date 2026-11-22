package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
)

func TestWhisperAppendOrderTimezonePaginationAndDelete(t *testing.T) {
	s := newTestService(t)
	for i := 0; i < 4; i++ {
		entry, err := s.AppendWhisper(fmt.Sprintf("想法 %d", i), []string{"p1"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if entry.ID == "" || !strings.HasPrefix(entry.ID, "whp_") {
			t.Fatalf("unstable id: %+v", entry)
		}
		if _, err := time.Parse(time.RFC3339, entry.AtText); err != nil {
			t.Fatalf("timestamp is not RFC3339: %q", entry.AtText)
		}
		if _, offset := entry.At.Zone(); offset != 8*3600 {
			t.Fatalf("timezone not preserved: %v", entry.At)
		}
	}
	raw, err := os.ReadFile(s.vault.WhisperPath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(raw), "<!-- whisper id=") != 4 {
		t.Fatalf("entries not appended: %s", raw)
	}
	entries, more, err := s.ListWhispers(2, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || !more || entries[0].Body != "想法 3" || entries[1].Body != "想法 2" {
		t.Fatalf("unexpected first page: %+v more=%v", entries, more)
	}
	next, more, err := s.ListWhispers(2, entries[len(entries)-1].Seq, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(next) != 2 || more || next[0].Body != "想法 1" {
		t.Fatalf("unexpected second page: %+v more=%v", next, more)
	}
	found, _, err := s.ListWhispers(10, 0, "想法 2")
	if err != nil || len(found) != 1 || found[0].Body != "想法 2" {
		t.Fatalf("search failed: %+v %v", found, err)
	}
	target := entries[0]
	if err := s.DeleteWhisper(target.ID, "owner_deleted"); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(s.vault.WhisperPath())
	if strings.Contains(string(raw), target.Body) {
		t.Fatal("deleted body remains in the readable log")
	}
	if !strings.Contains(string(raw), "whisper-deleted id="+target.ID) {
		t.Fatal("deletion tombstone missing")
	}
	after, _, err := s.ListWhispers(10, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range after {
		if e.ID == target.ID {
			t.Fatal("deleted entry still listed")
		}
	}
	// A loaded cursor that was just deleted must not replay the first page.
	older, _, err := s.ListWhispers(10, target.Seq, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range older {
		if e.Seq >= target.Seq {
			t.Fatalf("deleted cursor replayed newer entry: %+v", e)
		}
	}
	idx, err := s.RebuildWhisperIndex()
	if err != nil {
		t.Fatal(err)
	}
	if _, gone := idx.Deleted[target.ID]; !gone {
		t.Fatal("rebuild lost deletion state")
	}
}

func TestWhisperPartialTailIsReportedAndTimeSortIsStable(t *testing.T) {
	s := newTestService(t)
	raw := whisperHeader +
		"<!-- whisper id=old at=2026-11-10T10:00:00+08:00 -->\n旧的\n<!-- /whisper id=old -->\n\n" +
		"<!-- whisper id=new at=2026-11-12T10:00:00+08:00 -->\n新的\n<!-- /whisper id=new -->\n\n" +
		"<!-- whisper id=broken at=2026-11-13T10:00:00+08:00 -->\n写了一半"
	if err := os.MkdirAll(filepath.Dir(s.vault.WhisperPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.vault.WhisperPath(), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	idx, err := s.RebuildWhisperIndex()
	if err != nil {
		t.Fatal(err)
	}
	if !idx.CorruptTail || len(idx.Entries) != 2 {
		t.Fatalf("partial append not reported safely: %+v", idx)
	}
	entries, _, err := s.ListWhispers(10, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].ID != "new" || entries[1].ID != "old" {
		t.Fatalf("time ordering wrong: %+v", entries)
	}
	if recent := s.RecentWhispers(3); len(recent) != 2 || recent[0].ID != "old" || recent[1].ID != "new" {
		t.Fatalf("recent whispers not chronological: %+v", recent)
	}
}

func TestWhisperConcurrentAppendsRemainComplete(t *testing.T) {
	s := newTestService(t)
	var wg sync.WaitGroup
	const n = 24
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := s.AppendWhisper(fmt.Sprintf("并发-%02d", i), nil, nil); err != nil {
				t.Errorf("append %d: %v", i, err)
			}
		}(i)
	}
	wg.Wait()
	idx, err := s.RebuildWhisperIndex()
	if err != nil {
		t.Fatal(err)
	}
	if idx.CorruptTail || len(idx.DuplicateIDs) > 0 {
		t.Fatalf("corrupt concurrent append: %+v", idx)
	}
	if len(idx.Entries) != n {
		t.Fatalf("entries = %d, want %d", len(idx.Entries), n)
	}
	seen := map[string]bool{}
	for _, e := range idx.Entries {
		if seen[e.ID] {
			t.Fatalf("duplicate id %s", e.ID)
		}
		seen[e.ID] = true
		if strings.TrimSpace(e.Body) == "" {
			t.Fatal("empty body after concurrent append")
		}
	}
}

func TestWhisperInjectionWindowsAndBudget(t *testing.T) {
	s := newTestService(t)
	for i := 0; i < 6; i++ {
		if _, err := s.AppendWhisper(fmt.Sprintf("念头-%d", i), nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	ownerScope := scopeForChat(OwnerID, OwnerID, "web", "web:owner", "private")
	prompt := s.PromptForTurn(s.PreviewContext(ownerScope), nil, "在吗", "")
	for i := 0; i < 6; i++ {
		contains := strings.Contains(prompt, fmt.Sprintf("念头-%d", i))
		if i < 3 && contains {
			t.Fatalf("default injection included older whisper %d", i)
		}
		if i >= 3 && !contains {
			t.Fatalf("recent whisper %d missing", i)
		}
	}
	if !strings.Contains(prompt, "<private-whispers>") {
		t.Fatal("whisper block missing")
	}
	if err := s.UpdateConfig(func(c *config.Config) { c.Memory.WhisperRecent = 5; c.Memory.WhisperRecentChars = 2000 }); err != nil {
		t.Fatal(err)
	}
	prompt = s.PromptForTurn(s.PreviewContext(ownerScope), nil, "在吗", "")
	if !strings.Contains(prompt, "念头-1") || strings.Contains(prompt, "念头-0") {
		t.Fatal("configured 5-entry window wrong")
	}
	groupScope := scopeForChat("alice", "", "snowluma", "group:1", "group")
	if block := s.whisperPromptBlock(groupScope); block != "" {
		t.Fatalf("group received private whispers: %s", block)
	}
	otherScope := scopeForChat("alice", "alice", "telegram", "private:alice", "private")
	if block := s.whisperPromptBlock(otherScope); block != "" {
		t.Fatal("non-owner received private whispers")
	}
	if err := s.UpdateConfig(func(c *config.Config) { c.Memory.WhisperRecentChars = 40 }); err != nil {
		t.Fatal(err)
	}
	if block := s.whisperPromptBlock(ownerScope); len([]rune(block)) > 160 {
		t.Fatalf("whisper block ignored char budget: %d", len([]rune(block)))
	}
}

func TestWhisperDeleteInvalidatesOnlyDerivedMemory(t *testing.T) {
	s := newTestService(t)
	entry, err := s.AppendWhisper("关于雨的念头", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	msg := store.Message{ID: "msg_source", PeopleID: "owner", ConversationID: "web:owner", Role: "user", Content: "下雨了"}
	if _, err := s.st.AppendMessage(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	derived, err := s.addMemory(store.Memory{Title: "雨", Body: "只来自碎念", Visibility: "private", Importance: 2, Assertion: "inference", DerivedFrom: []string{entry.ID}, EventTime: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	mixed, err := s.addMemory(store.Memory{Title: "雨和消息", Body: "碎念+消息", Visibility: "private", Importance: 2, Assertion: "inference", DerivedFrom: []string{entry.ID, msg.ID}, SourceIDs: []string{msg.ID}, EventTime: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteWhisper(entry.ID, "owner_deleted"); err != nil {
		t.Fatal(err)
	}
	got := map[string]store.Memory{}
	for _, m := range s.st.Snapshot().Memories {
		got[m.ID] = m
	}
	if got[derived.ID].Status != "invalidated" {
		t.Fatalf("derived memory survived: %+v", got[derived.ID])
	}
	if got[mixed.ID].Status != "active" || contains(got[mixed.ID].DerivedFrom, entry.ID) {
		t.Fatalf("mixed memory should keep independent source: %+v", got[mixed.ID])
	}
	if out := s.retrieveMemories("雨", AgentSelfID, 10); len(out) != 1 || out[0].ID != mixed.ID {
		t.Fatalf("invalidated memory still retrievable: %+v", out)
	}
}

func TestHeartbeatWhisperToolDoesNotReplyAndPrivateRecallSuppressesNotify(t *testing.T) {
	s := newTestService(t)
	whisperTC := llm.ToolCall{ID: "w1", Type: "function"}
	whisperTC.Function.Name = "whisper_write"
	whisperTC.Function.Arguments = `{"body":"今天有点困，不想说"}`
	respondTC := llm.ToolCall{ID: "r1", Type: "function"}
	respondTC.Function.Name = "heartbeat_respond"
	respondTC.Function.Arguments = `{"outcome":"living","notify":false,"summary":"写了一句碎念"}`
	respondNotify := llm.ToolCall{ID: "r2", Type: "function"}
	respondNotify.Function.Name = "heartbeat_respond"
	respondNotify.Function.Arguments = `{"outcome":"living","notify":true,"summary":"想和主人说一句"}`
	s.SetLLM(&fakeLLM{responses: []llm.Response{
		{ToolCalls: []llm.ToolCall{whisperTC}, Content: "写了"},
		{ToolCalls: []llm.ToolCall{respondTC}},
	}})
	s.runHeartbeat("fallback", "测试碎念")
	if found, _, err := s.ListWhispers(10, 0, "困"); err != nil || len(found) == 0 {
		t.Fatalf("heartbeat whisper not written: %v", err)
	}
	if n := len(s.st.Snapshot().Outbox); n != 0 {
		t.Fatalf("whisper-only heartbeat sent a message: %d", n)
	}

	// Private recall must block the outward notification by ACL, not by model
	// self-restraint.
	s2 := newTestService(t)
	if _, err := s2.addMemory(store.Memory{Title: "私密抽屉", Body: "PRIVATE_ONLY", Visibility: "private", Importance: 4, EventTime: time.Now()}); err != nil {
		t.Fatal(err)
	}
	searchTC := llm.ToolCall{ID: "s1", Type: "function"}
	searchTC.Function.Name = "memory_search"
	searchTC.Function.Arguments = `{"query":"私密抽屉"}`
	s2.SetLLM(&fakeLLM{responses: []llm.Response{
		{ToolCalls: []llm.ToolCall{searchTC}, Content: "想起"},
		{ToolCalls: []llm.ToolCall{respondNotify}},
	}})
	s2.runHeartbeat("fallback", "测试私密")
	st := s2.st.Snapshot()
	if len(st.HeartbeatRuns) != 1 {
		t.Fatalf("runs = %d", len(st.HeartbeatRuns))
	}
	run := st.HeartbeatRuns[0]
	if !run.PrivateAccess || !run.NotifySuppressed {
		t.Fatalf("private access/disclosure not recorded: %+v", run)
	}
	if len(st.Outbox) != 0 {
		t.Fatal("private memory leaked through heartbeat notification")
	}
}

func TestHeartbeatToolsetIncludesWhisperAndDiary(t *testing.T) {
	s := newTestService(t)
	scope := TurnScope{ActorID: AgentSelfID, AudienceID: OwnerID, Channel: "internal", ConversationID: "heartbeat", ConversationType: "internal", Internal: true}
	names := map[string]bool{}
	for _, tool := range s.toolSpecsForScope(scope) {
		names[tool.Function.Name] = true
	}
	for _, want := range []string{"whisper_write", "whisper_search", "diary_write", "heartbeat_respond", "heartbeat_after"} {
		if !names[want] {
			t.Fatalf("heartbeat toolset missing %s", want)
		}
	}
	if _, err := s.execToolScope(context.Background(), "diary_write", `{"content":"今天有点安静。","mood":"平静","summary":"安静的一天"}`, &scope); err != nil {
		t.Fatal(err)
	}
	if n := len(s.st.Snapshot().Diaries); n != 1 {
		t.Fatalf("diary not written through heartbeat tool: %d", n)
	}
}

func TestWhisperToolsScope(t *testing.T) {
	s := newTestService(t)
	group := TurnScope{ActorID: OwnerID, AudienceID: "", Channel: "snowluma", ConversationID: "group:1", ConversationType: "group"}
	if _, err := s.execToolScope(context.Background(), "whisper_write", `{"body":"secret"}`, &group); err == nil {
		t.Fatal("group whisper write allowed")
	}
	other := TurnScope{ActorID: "alice", AudienceID: "alice", Channel: "telegram", ConversationID: "private:alice", ConversationType: "private"}
	allowed := map[string]bool{}
	for _, tool := range s.toolSpecsForScope(other) {
		allowed[tool.Function.Name] = true
	}
	if allowed["whisper_write"] || allowed["whisper_search"] || allowed["heartbeat_respond"] || allowed["memory_correct"] {
		t.Fatalf("owner/internal tools exposed to a public contact: %+v", allowed)
	}
	owner := scopeForChat(OwnerID, OwnerID, "web", "web:owner", "private")
	if _, err := s.execToolScope(context.Background(), "whisper_write", `{"body":"只给主人看"}`, &owner); err != nil {
		t.Fatalf("owner private whisper rejected: %v", err)
	}
}
