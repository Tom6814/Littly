package memory

import (
	"context"
	"testing"
)

type retrievalBenchmarkCase struct {
	name           string
	viewer         Viewer
	query          string
	wantEventIDs   []string
	forbiddenEvent []string
}

// TestRetrievalBenchmarkLexicalBaseline is the fixed quality gate for memory
// retrieval. It is intentionally small and deterministic: future ranking or
// embedding adapters must beat or preserve this baseline instead of being
// tuned by intuition (SPEC §10.4).
func TestRetrievalBenchmarkLexicalBaseline(t *testing.T) {
	ctx := context.Background()
	eventStore := openRecallStore(t)
	seedAudienceEvents(t, eventStore)
	recaller := NewLexicalRecaller(eventStore)
	cases := []retrievalBenchmarkCase{
		{name: "dyad exact concern", viewer: Viewer{PeopleID: "person-a", ConversationID: "conv-a"}, query: "面试 紧张", wantEventIDs: []string{"a-private"}, forbiddenEvent: []string{"b-private", "whisper"}},
		{name: "other dyad travel", viewer: Viewer{PeopleID: "person-b", ConversationID: "conv-b"}, query: "旅行", wantEventIDs: []string{"b-private"}, forbiddenEvent: []string{"a-private", "whisper"}},
		{name: "group location", viewer: Viewer{PeopleID: "person-d", ConversationID: "group-1"}, query: "面试 地点", wantEventIDs: []string{"group"}, forbiddenEvent: []string{"a-private", "b-private", "whisper"}},
		{name: "public knowledge-like memory", viewer: Viewer{PeopleID: "person-b", ConversationID: "conv-b"}, query: "面试 心得", wantEventIDs: []string{"public"}, forbiddenEvent: []string{"a-private", "whisper"}},
	}
	hits := 0
	for _, tc := range cases {
		items, err := recaller.Recall(ctx, RecallQuery{InstanceID: "littly", Viewer: tc.viewer, Text: tc.query, Limit: 3})
		if err != nil {
			t.Fatalf("%s recall: %v", tc.name, err)
		}
		matched := false
		for _, item := range items {
			for _, want := range tc.wantEventIDs {
				if item.SourceEventID == want {
					matched = true
				}
			}
			for _, forbidden := range tc.forbiddenEvent {
				if item.SourceEventID == forbidden {
					t.Fatalf("%s leaked forbidden memory: %+v", tc.name, item)
				}
			}
		}
		if matched {
			hits++
		} else {
			t.Errorf("%s missing wanted memory in %+v", tc.name, items)
		}
	}
	if hits != len(cases) {
		t.Fatalf("lexical retrieval baseline regressed: %d/%d hits", hits, len(cases))
	}
}
