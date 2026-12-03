package app

import (
	"context"
	"strings"
	"testing"

	"github.com/felinics/memoh/internal/littly/store"
)

func TestSoloGoalCompletionClaimNeedsExistingEvidence(t *testing.T) {
	for _, tc := range []struct {
		name     string
		evidence string
	}{
		{name: "missing"},
		{name: "invented", evidence: "artifact-does-not-exist"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestService(t)
			_, err := s.st.AppendMessage(t.Context(), store.Message{ID: "goal-source", PeopleID: "owner", ConversationID: "web:owner", Channel: "web", Role: "user", Content: "Need research goal"})
			if err != nil {
				t.Fatal(err)
			}
			model := &scriptedLLM{responses: []string{`{"kind":"research","title":"规划研究","note":"先做一份初步研究笔记。","goal_title":"完成研究","next_step":"核对来源"}`}}
			s.SetLLM(model)
			if _, err := s.RunSoloActivity(context.Background()); err != nil {
				t.Fatal(err)
			}
			goal := s.st.Snapshot().Goals[0]
			claim := `{"kind":"write","title":"完成研究","note":"笔记写好了。","goal_id":"` + goal.ID + `","goal_done":true`
			if tc.evidence != "" {
				claim += `,"completed_evidence_artifact_ids":["` + tc.evidence + `"]`
			}
			claim += "}"
			model.responses = []string{claim}
			if _, err := s.RunSoloActivity(context.Background()); err != nil {
				t.Fatal(err)
			}
			st := s.st.Snapshot()
			if st.Goals[0].Status != "active" || st.Goals[0].Progress >= 100 || st.Goals[0].NextStep == "" {
				t.Fatalf("unverified completion accepted: %+v", st.Goals[0])
			}
			found := false
			for _, ev := range st.Events {
				if ev.Kind == "goal_completion_unverified" && strings.Contains(ev.Title, "证据") {
					found = true
				}
			}
			if !found {
				t.Fatal("completion rejection not recorded")
			}
		})
	}
}

func TestSoloGoalCannotResolveUnknownReferenceOrInflateProgress(t *testing.T) {
	s := newTestService(t)
	s.SetLLM(&scriptedLLM{responses: []string{
		`{"kind":"learn","title":"学习A","note":"记下第一阶段。","goal_title":"掌握主题","next_step":"继续B"}`,
		`{"kind":"learn","title":"学习B","note":"记下第二阶段。","goal_id":"missing","goal_title":"意外新目标","next_step":"继续C"}`,
	}})
	if _, err := s.RunSoloActivity(t.Context()); err != nil {
		t.Fatal(err)
	}
	first := s.st.Snapshot().Goals[0]
	if first.Progress != 0 {
		t.Fatalf("model activity inflated percentage without a denominator: %d", first.Progress)
	}
	if _, err := s.RunSoloActivity(t.Context()); err != nil {
		t.Fatal(err)
	}
	st := s.st.Snapshot()
	if len(st.Goals) != 1 || st.Goals[0].ID != first.ID || st.Goals[0].Progress != 0 {
		t.Fatalf("unknown goal reference changed durable plan: %+v", st.Goals)
	}
	if st.Activities[1].GoalID != "" {
		t.Fatalf("activity linked to non-existent goal: %+v", st.Activities[1])
	}
}

func TestSoloGoalKindIsAllowlisted(t *testing.T) {
	p := &scriptedLLM{responses: []string{`{"kind":"untrusted-tool","title":"Write something","note":"Recorded outcome."}`}}
	s := newTestService(t)
	s.SetLLM(p)
	plan := s.planSolo(t.Context())
	if plan.Kind != "write" {
		t.Fatalf("unsupported kind = %q", plan.Kind)
	}
}
