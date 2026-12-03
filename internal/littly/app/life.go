package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
)

type soloPlan struct {
	Kind                         string   `json:"kind"`
	Title                        string   `json:"title"`
	Note                         string   `json:"note"`
	GoalID                       string   `json:"goal_id"`
	GoalTitle                    string   `json:"goal_title"`
	NextStep                     string   `json:"next_step"`
	GoalDone                     bool     `json:"goal_done"`
	CompletedEvidenceArtifactIDs []string `json:"completed_evidence_artifact_ids"`
}

// tactiveGoals returns open goals, oldest first. An empty status is a legacy
// active value and is normalized when the goal is next updated.
func tactiveGoals(st *store.State, limit int) []store.Goal {
	out := make([]store.Goal, 0, limit)
	for _, g := range st.Goals {
		if g.Status != "" && g.Status != "active" {
			continue
		}
		out = append(out, g)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// RunSoloActivity creates one bounded, persistent activity and its note
// artifact. A write error remains a failed activity; it is never labelled done.
func (s *Service) RunSoloActivity(ctx context.Context) (store.Activity, error) {
	if cur := s.currentRunningActivity(); cur != nil {
		return *cur, nil
	}
	plan := s.planSolo(ctx)
	if err := ctx.Err(); err != nil {
		return store.Activity{}, err
	}
	now := s.Now().UTC()
	a := store.Activity{ID: store.NewID("act"), Kind: plan.Kind, Title: plan.Title, Detail: "她自己的时间", Status: "running", Progress: 10, StartedAt: &now, CreatedAt: now, UpdatedAt: now}
	claimed := false
	if err := s.st.Mutate(func(st *store.State) error {
		for _, existing := range st.Activities {
			if existing.Status == "running" || existing.Status == "paused" {
				a = existing
				return nil
			}
		}
		claimed = true
		st.Activities = append(st.Activities, a)
		st.Runtime.CurrentActivityID = a.ID
		st.Runtime.Attention = "正在" + plan.Title
		s.st.AppendEvent(st, "activity", "开始："+plan.Title, "", "", a.ID)
		return nil
	}); err != nil {
		return a, err
	}
	if !claimed {
		return a, nil
	}
	path := filepath.Join("home", "notes", now.Format("20060102-150405")+"-"+slug(plan.Title)+".md")
	content := "# " + plan.Title + "\n\n" + strings.TrimSpace(plan.Note) + "\n"
	written, err := s.toolFileWrite(path, content)
	if err != nil {
		_ = s.failActivity(a.ID, "写笔记失败："+err.Error())
		return a, err
	}
	var receipt struct {
		ArtifactID string `json:"artifact_id"`
	}
	if json.Unmarshal([]byte(written), &receipt) != nil {
		receipt.ArtifactID = ""
	}
	if err := s.finishActivity(a.ID, plan.Note, 100); err != nil {
		return a, err
	}
	s.applySoloGoal(plan, a.ID, receipt.ArtifactID, now)
	if _, memoryErr := s.SubmitMemory(context.Background(), MemoryCommand{
		Intent: IntentObserve, Title: plan.Title, Body: truncate(plan.Note, 400),
		Domain: "life", Kind: "episodic", Assertion: "agent_feeling",
		Importance: 2, Visibility: "public", EventTime: now, EventTimeKnown: true,
		TimePrecision: store.PrecisionMinute, Origin: "activity",
	}); memoryErr != nil {
		s.log.Warn("littly: solo activity memory", "err", memoryErr)
	}
	st := s.st.Snapshot()
	for _, x := range st.Activities {
		if x.ID == a.ID {
			return x, nil
		}
	}
	return a, nil
}

func (s *Service) currentRunningActivity() *store.Activity {
	var out *store.Activity
	_ = s.st.View(func(st *store.State) error {
		for i := range st.Activities {
			if st.Activities[i].Status == "running" || st.Activities[i].Status == "paused" {
				copy := st.Activities[i]
				out = &copy
				return nil
			}
		}
		return nil
	})
	return out
}

func (s *Service) finishActivity(id, summary string, progress int) error {
	now := s.Now().UTC()
	return s.st.Mutate(func(st *store.State) error {
		for i := range st.Activities {
			a := &st.Activities[i]
			if a.ID != id {
				continue
			}
			a.Status = "done"
			a.Progress = progress
			a.Summary = truncate(summary, 400)
			a.EndedAt = &now
			a.UpdatedAt = now
			if st.Runtime.CurrentActivityID == id {
				st.Runtime.CurrentActivityID = ""
				st.Runtime.Attention = ""
			}
			s.st.AppendEvent(st, "activity", "完成："+a.Title, truncate(summary, 80), "", id)
			return nil
		}
		return fmt.Errorf("activity not found")
	})
}

func (s *Service) failActivity(id, reason string) error {
	now := s.Now().UTC()
	return s.st.Mutate(func(st *store.State) error {
		for i := range st.Activities {
			a := &st.Activities[i]
			if a.ID != id {
				continue
			}
			a.Status = "failed"
			a.Summary = truncate(reason, 400)
			a.EndedAt = &now
			a.UpdatedAt = now
			if st.Runtime.CurrentActivityID == id {
				st.Runtime.CurrentActivityID = ""
				st.Runtime.Attention = ""
			}
			s.st.AppendEvent(st, "activity", "失败："+a.Title, truncate(reason, 80), "", id)
			return nil
		}
		return fmt.Errorf("activity not found")
	})
}

func validSoloKind(kind string) bool {
	switch strings.TrimSpace(kind) {
	case "learn", "research", "organize", "write", "create", "maintain":
		return true
	default:
		return false
	}
}

func (s *Service) planSolo(ctx context.Context) soloPlan {
	if client := s.LLM(); client != nil {
		system := `你在过自己的时间，不是回复谁。决定做一件小事，并写一段第一人称的小笔记。
继续目标时只能使用清单里的 goal_id；不要为了声称完成而编造证据。只有当清单中已有的真实产物确实满足目标时，才能设置 goal_done=true，并在 completed_evidence_artifact_ids 中列出对应产物 ID。新写的这篇笔记只能证明写过这篇笔记，不能单独证明整个目标完成。没有把握时保留 goal_done=false，并写清下一步。
只输出 JSON：{"kind":"learn|research|organize|write|create|maintain","title":"不超过60字","note":"简短第一人称记录本次实际完成的事","goal_id":"要继续的目标id，没有就留空","goal_title":"确实需要多次推进的新目标名，没有就留空","next_step":"下一步；没有则留空","goal_done":false,"completed_evidence_artifact_ids":[]}`
		user := "最近的记忆：" + s.recentMemoryTitles(8) + "\n状态：" + s.stateText() + s.goalsForPrompt()
		raw, err := client.Chat(ctx, llm.Request{Messages: []llm.Message{{Role: llm.RoleSystem, Content: system}, {Role: llm.RoleUser, Content: user}}, Temperature: 0.8, MaxTokens: 700})
		if err == nil {
			var p soloPlan
			if llm.ParseJSONInto(raw.Content, &p) == nil && strings.TrimSpace(p.Title) != "" && strings.TrimSpace(p.Note) != "" {
				if !validSoloKind(p.Kind) {
					p.Kind = "write"
				}
				p.Title = truncate(strings.TrimSpace(p.Title), 60)
				p.Note = truncate(strings.TrimSpace(p.Note), 4000)
				p.GoalID = strings.TrimSpace(p.GoalID)
				p.GoalTitle = truncate(strings.TrimSpace(p.GoalTitle), 60)
				p.NextStep = truncate(strings.TrimSpace(p.NextStep), 240)
				return p
			}
		}
	}
	titles := s.recentMemoryTitles(3)
	note := "今天没什么人找我，我翻了翻自己的记忆。"
	if titles != "" {
		note += "最近记着：" + titles + "。"
	}
	note += "\n把这些先收一收，等想清楚了再接着写。"
	return soloPlan{Kind: "write", Title: "整理最近的想法", Note: note}
}

func (s *Service) goalsForPrompt() string {
	snapshot := s.st.Snapshot()
	goals := tactiveGoals(&snapshot, 3)
	if len(goals) == 0 {
		return ""
	}
	artifacts := make(map[string]store.Artifact, len(snapshot.Artifacts))
	for _, artifact := range snapshot.Artifacts {
		artifacts[artifact.ID] = artifact
	}
	var b strings.Builder
	b.WriteString("\n在推进的事：")
	for _, g := range goals {
		b.WriteString("\n- id=" + g.ID + " 标题=" + g.Title)
		if g.NextStep != "" {
			b.WriteString(" 下一步=" + g.NextStep)
		}
		if len(g.EvidenceArtifactIDs) > 0 {
			b.WriteString(" 已登记产物：")
			for _, id := range g.EvidenceArtifactIDs {
				if artifact, ok := artifacts[id]; ok {
					b.WriteString(" [id=" + id + " 标题=" + artifact.Title + " 路径=" + artifact.Path + "]")
				}
			}
		}
	}
	b.WriteString("\n完成判定：只能引用清单中已登记且仍存在的产物。新写的活动笔记不是目标完成证据；不确定就继续保持未完成并写下一步。")
	return b.String()
}

// applySoloGoal links work to a durable goal. The model may suggest a
// completion, but the runtime only accepts it when the activity is completed
// and it cites an existing artifact already attached to that goal.
func (s *Service) applySoloGoal(plan soloPlan, activityID, artifactID string, now time.Time) {
	err := s.st.Mutate(func(st *store.State) error {
		activityIndex := -1
		for i := range st.Activities {
			if st.Activities[i].ID == activityID {
				activityIndex = i
				break
			}
		}
		if activityIndex < 0 || st.Activities[activityIndex].Status != "done" {
			return nil
		}
		activity := &st.Activities[activityIndex]
		artifactExists := func(id string) bool {
			if id == "" || !contains(activity.ArtifactIDs, id) {
				return false
			}
			for _, artifact := range st.Artifacts {
				if artifact.ID == id && (artifact.ActivityID == "" || artifact.ActivityID == activityID) {
					return true
				}
			}
			return false
		}
		target := -1
		if plan.GoalID != "" {
			for i := range st.Goals {
				if st.Goals[i].ID == plan.GoalID && (st.Goals[i].Status == "" || st.Goals[i].Status == "active") {
					target = i
					break
				}
			}
			if target < 0 {
				s.st.AppendEvent(st, "goal_reference_unknown", "未关联未知目标", truncate(plan.GoalID, 80), "", activityID)
				return nil
			}
		} else if plan.GoalTitle != "" {
			st.Goals = append(st.Goals, store.Goal{
				ID: store.NewID("goal"), Title: truncate(plan.GoalTitle, 60), Detail: plan.Note,
				Kind: plan.Kind, Status: "active", Priority: 2, Progress: 0,
				NextStep: plan.NextStep, CreatedAt: now, UpdatedAt: now,
			})
			target = len(st.Goals) - 1
		}
		if target < 0 {
			return nil
		}
		goal := &st.Goals[target]
		priorEvidence := append([]string(nil), goal.EvidenceArtifactIDs...)
		activity.GoalID = goal.ID
		if artifactID != "" && artifactExists(artifactID) && !contains(goal.EvidenceArtifactIDs, artifactID) {
			goal.EvidenceArtifactIDs = append(goal.EvidenceArtifactIDs, artifactID)
		}
		goal.NextStep = plan.NextStep
		goal.UpdatedAt = now
		if plan.GoalDone {
			validEvidence := len(plan.CompletedEvidenceArtifactIDs) > 0
			for _, id := range plan.CompletedEvidenceArtifactIDs {
				if !contains(priorEvidence, id) {
					validEvidence = false
					break
				}
				found := false
				for _, artifact := range st.Artifacts {
					if artifact.ID == id {
						found = true
						break
					}
				}
				if !found {
					validEvidence = false
					break
				}
			}
			if !validEvidence {
				goal.Status = "active"
				goal.Progress = min(max(goal.Progress, 0), 99)
				if goal.NextStep == "" {
					goal.NextStep = "核验已有产物是否满足目标，并补充可检查的证据"
				}
				s.st.AppendEvent(st, "goal_completion_unverified", "完成声明缺少可验证证据", goal.Title, "", activityID)
				return nil
			}
			goal.Status = "done"
			goal.Progress = 100
			goal.NextStep = ""
			s.st.AppendEvent(st, "goal", "完成："+goal.Title, strings.Join(plan.CompletedEvidenceArtifactIDs, ","), "", activityID)
			return nil
		}
		s.st.AppendEvent(st, "goal", "推进："+goal.Title, truncate(plan.NextStep, 80), "", activityID)
		return nil
	})
	if err != nil {
		s.log.Warn("littly: solo goal", "err", err)
	}
}

func (s *Service) recentMemoryTitles(n int) string {
	st := s.st.Snapshot()
	var out []string
	for i := len(st.Memories) - 1; i >= 0 && len(out) < n; i-- {
		if st.Memories[i].Visibility != "public" {
			continue
		}
		out = append(out, st.Memories[i].Title)
	}
	return strings.Join(out, "；")
}

func slug(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > 16 {
		r = r[:16]
	}
	out := make([]rune, 0, len(r))
	for _, c := range r {
		if c == ' ' || c == '/' || c == '\\' || c == ':' {
			continue
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return "note"
	}
	return string(out)
}

var _ = json.Marshal
var _ = os.Getenv

// dueLifeWork separates private reconciliation of what already happened from
// optional autonomous outward activity.
func (s *Service) dueLifeWork(local time.Time) (dream, activity bool) {
	cfg := s.Config()
	dream = os.Getenv("LITTLY_AUTO_DREAM") != "0" && !cfg.Memory.DreamPaused && s.LLM() != nil && s.dreamDue(local)
	activity = os.Getenv("LITTLY_AUTO_ACTIVITY") != "0" && cfg.Workbench.AutoActivityMinutes > 0 && s.LLM() != nil && s.autoActivityDue(local)
	return dream, activity
}

// tickLife runs private Dream reconciliation and autonomous solo activity as
// separate work classes. Dream is selected first; neither work is a chat reply.
func (s *Service) tickLife(local time.Time) {
	dream, activity := s.dueLifeWork(local)
	if !dream && !activity {
		return
	}
	s.mu.Lock()
	busy := s.heartRunning
	s.mu.Unlock()
	if busy {
		return
	}
	var work func(context.Context) error
	if dream {
		work = func(ctx context.Context) error { _, err := s.RunDream(ctx); return err }
	} else {
		work = func(ctx context.Context) error { _, err := s.RunSoloActivity(ctx); return err }
	}
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return
	}
	s.wg.Add(1)
	stop := s.stop
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan struct{})
		go func() {
			select {
			case <-stop:
				cancel()
			case <-done:
			}
		}()
		defer close(done)
		if err := work(ctx); err != nil {
			s.log.Warn("littly: auto life", "err", err)
		}
	}()
}

func (s *Service) dreamDue(local time.Time) bool {
	if local.Hour() != s.Config().Memory.DreamHour {
		return false
	}
	st := s.st.Snapshot()
	day := local.Format("2006-01-02")
	for _, dream := range st.Dreams {
		if dream.Status != "failed" && dream.StartedAt.In(local.Location()).Format("2006-01-02") == day {
			return false
		}
	}
	return true
}

func (s *Service) autoActivityDue(local time.Time) bool {
	cfg := s.Config()
	if !isDay(local, cfg.Heartbeat.DayStart, cfg.Heartbeat.DayEnd) || s.currentRunningActivity() != nil {
		return false
	}
	st := s.st.Snapshot()
	var last time.Time
	for _, activity := range st.Activities {
		if activity.CreatedAt.After(last) {
			last = activity.CreatedAt
		}
	}
	return last.IsZero() || local.Sub(last) > time.Duration(cfg.Workbench.AutoActivityMinutes)*time.Minute
}
