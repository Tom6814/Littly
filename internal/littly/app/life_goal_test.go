package app

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
)

// scriptedLLM returns one queued answer per call and records the prompts.
type scriptedLLM struct {
	mu        sync.Mutex
	responses []string
	requests  []llm.Request
}

func (m *scriptedLLM) Model() string { return "scripted" }
func (m *scriptedLLM) Chat(_ context.Context, req llm.Request) (llm.Response, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests = append(m.requests, req)
	out := `{"memories":[],"threads":[],"reflections":[]}`
	if len(m.responses) > 0 {
		out = m.responses[0]
		m.responses = m.responses[1:]
	}
	return llm.Response{Content: out}, nil
}

func lastPrompt(m *scriptedLLM) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.requests) == 0 {
		return ""
	}
	req := m.requests[len(m.requests)-1]
	parts := make([]string, 0, len(req.Messages))
	for _, msg := range req.Messages {
		parts = append(parts, msg.Content)
	}
	return strings.Join(parts, "\n")
}

// A multi-day goal is created by the first activity, carried into the next
// prompt with its next step, and closed only when the plan says it is done.
func TestSoloActivityContinuesTheSameGoal(t *testing.T) {
	s := newTestService(t)
	model := &scriptedLLM{responses: []string{
		`{"kind":"research","title":"翻浏览器历史","note":"我想弄明白浏览器会话是怎么留下来的。","goal_title":"搞懂浏览器会话","next_step":"读官方文档"}`,
	}}
	s.SetLLM(model)
	if _, err := s.RunSoloActivity(context.Background()); err != nil {
		t.Fatal(err)
	}
	snapshot := s.st.Snapshot()
	if len(snapshot.Goals) != 1 {
		t.Fatalf("goals=%d, want 1", len(snapshot.Goals))
	}
	goal := snapshot.Goals[0]
	if goal.Status != "active" || goal.NextStep != "读官方文档" {
		t.Fatalf("goal=%+v", goal)
	}
	if len(goal.EvidenceArtifactIDs) != 1 {
		t.Fatalf("goal evidence=%v", goal.EvidenceArtifactIDs)
	}
	var linked bool
	for _, a := range snapshot.Activities {
		if a.ID == snapshot.Runtime.CurrentActivityID && a.GoalID == goal.ID {
			linked = true
		}
	}
	if !linked && snapshot.Runtime.CurrentActivityID != "" {
		t.Fatalf("activity was not linked to the goal")
	}

	// The next day's plan must see the open goal and its next step.
	model.responses = []string{`{"kind":"research","title":"读官方文档","note":"我把文档翻完了一半。","goal_id":"` + goal.ID + `","next_step":"写下结论"}`}
	model.mu.Lock()
	model.requests = nil
	model.mu.Unlock()
	if _, err := s.RunSoloActivity(context.Background()); err != nil {
		t.Fatal(err)
	}
	prompt := lastPrompt(model)
	if !strings.Contains(prompt, "在推进的事") || !strings.Contains(prompt, "读官方文档") {
		t.Fatalf("prompt did not carry the open goal: %s", prompt)
	}
	snapshot = s.st.Snapshot()
	if len(snapshot.Goals) != 1 {
		t.Fatalf("a continuation created a second goal: %d", len(snapshot.Goals))
	}
	goal = snapshot.Goals[0]
	if goal.NextStep != "写下结论" || len(goal.EvidenceArtifactIDs) != 2 || goal.Progress != 0 {
		t.Fatalf("goal after continuation=%+v", goal)
	}
	for _, a := range snapshot.Activities {
		if a.Status == "done" && a.GoalID != goal.ID {
			t.Fatalf("activity %q was not linked: %q", a.Title, a.GoalID)
		}
	}

	// A completion claim cites an already-recorded artifact. Merely writing a
	// note in the same activity is not proof that the multi-day goal is done.
	model.responses = []string{`{"kind":"write","title":"写下结论","note":"我把结论写下来了。","goal_id":"` + goal.ID + `","goal_done":true,"completed_evidence_artifact_ids":["` + goal.EvidenceArtifactIDs[0] + `"]}`}
	if _, err := s.RunSoloActivity(context.Background()); err != nil {
		t.Fatal(err)
	}
	snapshot = s.st.Snapshot()
	if snapshot.Goals[0].Status != "done" || snapshot.Goals[0].Progress != 100 {
		t.Fatalf("goal not closed: %+v", snapshot.Goals[0])
	}
	if got := s.goalsForPrompt(); strings.Contains(got, "搞懂浏览器会话") {
		t.Fatalf("completed goal still offered to the planner: %s", got)
	}
}

// An unknown goal id must not create a goal or fail the activity.
func TestSoloActivityIgnoresUnknownGoalID(t *testing.T) {
	s := newTestService(t)
	s.SetLLM(&scriptedLLM{responses: []string{
		`{"kind":"write","title":"随手写","note":"随便写两句。","goal_id":"goal_missing","next_step":"没有下一步"}`,
	}})
	if _, err := s.RunSoloActivity(context.Background()); err != nil {
		t.Fatal(err)
	}
	if goals := s.st.Snapshot().Goals; len(goals) != 0 {
		t.Fatalf("unknown goal id created %d goals", len(goals))
	}
}

var _ = store.Goal{}

// A goal started before a restart is still there afterwards, and the next
// activity continues it instead of starting over.
func TestGoalSurvivesRestartAndContinues(t *testing.T) {
	dir := t.TempDir()
	first := newServiceAt(t, dir)
	first.SetLLM(&scriptedLLM{responses: []string{
		`{"kind":"research","title":"开始读资料","note":"先看看资料。","goal_title":"整理资料","next_step":"读完第一章"}`,
	}})
	if _, err := first.RunSoloActivity(context.Background()); err != nil {
		t.Fatal(err)
	}
	snapshot := first.st.Snapshot()
	if len(snapshot.Goals) != 1 {
		t.Fatalf("goals=%d", len(snapshot.Goals))
	}
	goalID := snapshot.Goals[0].ID
	first.Stop()

	second := newServiceAt(t, dir)
	second.SetLLM(&scriptedLLM{responses: []string{
		`{"kind":"research","title":"读完第一章","note":"第一章读完了。","goal_id":"` + goalID + `","next_step":"读第二章"}`,
	}})
	if _, err := second.RunSoloActivity(context.Background()); err != nil {
		t.Fatal(err)
	}
	snapshot = second.st.Snapshot()
	if len(snapshot.Goals) != 1 || snapshot.Goals[0].ID != goalID {
		t.Fatalf("restart lost or duplicated the goal: %+v", snapshot.Goals)
	}
	if snapshot.Goals[0].NextStep != "读第二章" {
		t.Fatalf("next step not continued: %q", snapshot.Goals[0].NextStep)
	}
	second.Stop()
}

// The today payload carries only the artifacts the visible activities and goals
// point at, so the page can open real files.
func TestTodayPayloadCarriesReferencedArtifacts(t *testing.T) {
	s := newTestService(t)
	s.SetLLM(&scriptedLLM{responses: []string{
		`{"kind":"research","title":"写点东西","note":"写完了。","goal_title":"写完这件小事","next_step":"再看一遍"}`,
	}})
	if _, err := s.RunSoloActivity(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(s)
	payload := h.todayPayload()
	arts, _ := payload["artifacts"].([]store.Artifact)
	if len(arts) != 1 {
		t.Fatalf("artifacts=%d, want the one the activity produced", len(arts))
	}
	if arts[0].Path == "" {
		t.Fatalf("artifact path missing: %+v", arts[0])
	}
	views, _ := payload["goals"].([]map[string]any)
	if len(views) != 1 {
		t.Fatalf("goals=%v", views)
	}
	ids, _ := views[0]["evidence_ids"].([]string)
	if len(ids) != 1 || ids[0] != arts[0].ID {
		t.Fatalf("goal evidence=%v artifact=%s", ids, arts[0].ID)
	}
}

// Her activity timestamps and artifact names come from the service clock, not
// the host wall clock: replay and tests must see the instants the scheduler saw.
func TestSoloActivityUsesInjectedClock(t *testing.T) {
	s := newTestService(t)
	s.SetLLM(&scriptedLLM{responses: []string{
		`{"kind":"write","title":"按自己的时间写","note":"用注入的时间写一篇。"}`,
	}})
	fixed := time.Date(2026, 11, 29, 10, 30, 0, 0, time.UTC)
	s.SetClock(FixedClock{T: fixed})
	activity, err := s.RunSoloActivity(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !activity.CreatedAt.Equal(fixed) || activity.StartedAt == nil || !activity.StartedAt.Equal(fixed) {
		t.Fatalf("activity timestamps=%v started=%v, want %v", activity.CreatedAt, activity.StartedAt, fixed)
	}
	st := s.st.Snapshot()
	if len(st.Artifacts) != 1 {
		t.Fatalf("artifacts=%d", len(st.Artifacts))
	}
	if !strings.Contains(st.Artifacts[0].Path, "20261129-103000") {
		t.Fatalf("artifact path=%q does not use the injected clock", st.Artifacts[0].Path)
	}
	if !st.Artifacts[0].CreatedAt.Equal(fixed) {
		t.Fatalf("artifact created=%v, want %v", st.Artifacts[0].CreatedAt, fixed)
	}
}
