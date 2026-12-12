package store

import (
	"testing"
	"time"
)

func TestAnalyzeV2StateIsDeterministicAndEvidenceStrict(t *testing.T) {
	at := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	state := State{
		Messages: []Message{
			{ID: "m1", ConversationID: "c1", ConversationType: "private", Channel: "web", PeopleID: "owner", Role: "user", Content: "明天面试", At: at},
			{ID: "m2", ConversationID: "c1", ConversationType: "private", Channel: "web", PeopleID: "owner", Role: "assistant", Content: "我记得", At: at.Add(time.Minute)},
			{ID: "m2", Content: "duplicate", At: at.Add(2 * time.Minute)},
			{ID: "bad", Content: "", At: at},
		},
		Memories: []Memory{
			{ID: "mem-ok", Kind: "episodic", Body: "owner 明天有面试", Status: "active", Visibility: "relationship", VisibilityPeopleID: "owner", SourceIDs: []string{"m1", "m2"}},
			{ID: "mem-review", Kind: "semantic", Body: "owner 喜欢安静", Status: "active", Visibility: "public", SourceIDs: []string{"missing"}},
			{ID: "mem-drop", Body: "旧记忆", Status: "retracted", Visibility: "public", SourceIDs: []string{"m1"}},
		},
		Diaries: []Diary{{ID: "d1", Content: "今天陪他紧张了一次", At: at}},
		Goals:   []Goal{{ID: "g1", Title: "提醒面试"}},
		Outbox:  []Outbox{{ID: "o1"}},
	}
	first := AnalyzeV2State(state, at)
	second := AnalyzeV2State(state, at)
	if first.Report.MessageEventsPlanned != 2 || first.Report.MessagesSkipped != 2 {
		t.Fatalf("message counts wrong: %+v", first.Report)
	}
	if first.Report.MemoriesPlanned != 1 || first.Report.MemoriesNeedReview != 1 || first.Report.MemoriesDropped != 1 {
		t.Fatalf("memory counts wrong: %+v", first.Report)
	}
	if first.Report.DiariesPlanned != 1 || first.Report.GoalsNeedReview != 1 || first.Report.MachineRowsDropped != 1 {
		t.Fatalf("derived counts wrong: %+v", first.Report)
	}
	if len(first.MemoryCandidates) != 3 || first.MemoryCandidates[0].Decision != "import" || first.MemoryCandidates[0].AudienceScope != AudienceDyadPrivate {
		t.Fatalf("memory candidates wrong: %+v", first.MemoryCandidates)
	}
	if len(first.Report.Warnings) != 2 {
		t.Fatalf("warnings missing: %+v", first.Report)
	}
	if first.Report.GeneratedAt != second.Report.GeneratedAt || len(first.MessageEventIDs) != len(second.MessageEventIDs) {
		t.Fatal("analysis is not deterministic")
	}
}

func TestAnalyzeV2StateBindingsRequireUnambiguousBehavioralEvidence(t *testing.T) {
	at := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	state := State{
		People: []Person{
			{ID: "owner", DisplayName: "Silver", Channel: "web", ExternalID: "owner"},
			{ID: "alice", DisplayName: "Alice", Channel: "snowluma", ExternalID: "u1"},
			{ID: "alice-copy", DisplayName: "Alice Copy", Channel: "snowluma", ExternalID: "u1"},
		},
		Messages: []Message{{ID: "m1", ConversationID: "c1", Channel: "web", PeopleID: "owner", Role: "user", Content: "你好", At: at}},
	}
	plan := AnalyzeV2State(state, at)
	if plan.Report.PeoplePlanned != 3 || plan.Report.AccountBindingsPlanned != 1 || plan.Report.AccountBindingsReview != 2 {
		t.Fatalf("binding counts wrong: %+v", plan.Report)
	}
	byPerson := map[string]AccountBindingCandidate{}
	for _, candidate := range plan.BindingCandidates {
		byPerson[candidate.LegacyPersonID] = candidate
	}
	if byPerson["owner"].Decision != "import" || byPerson["owner"].ConversationID != "c1" || len(byPerson["owner"].EvidenceIDs) != 1 {
		t.Fatalf("owner binding wrong: %+v", byPerson["owner"])
	}
	if byPerson["alice"].Decision != "review" || byPerson["alice-copy"].Decision != "review" {
		t.Fatalf("ambiguous binding must stay in review: %+v", plan.BindingCandidates)
	}
}
