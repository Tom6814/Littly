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
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Note  string `json:"note"`
}

// RunSoloActivity gives her an empty block of her own time. With an LLM she
// chooses a small activity and writes a first-person note; without one the
// engine falls back to a deterministic tidy-up note. Always leaves an activity
// row and an artifact under home/notes.
func (s *Service) RunSoloActivity(ctx context.Context) (store.Activity, error) {
	if cur := s.currentRunningActivity(); cur != nil {
		return *cur, nil
	}
	plan := s.planSolo(ctx)
	if err := ctx.Err(); err != nil {
		return store.Activity{}, err
	}
	now := nowUTC()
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
	path := filepath.Join("home", "notes", time.Now().Format("20060102-150405")+"-"+slug(plan.Title)+".md")
	content := "# " + plan.Title + "\n\n" + strings.TrimSpace(plan.Note) + "\n"
	if _, err := s.toolFileWrite(path, content); err != nil {
		_ = s.finishActivity(a.ID, "写笔记失败："+err.Error(), 100)
		return a, err
	}
	if err := s.finishActivity(a.ID, plan.Note, 100); err != nil {
		return a, err
	}
	// Her own finished activity is one more write through the command service,
	// so two runs that produced the same note do not become two memories.
	if _, memoryErr := s.SubmitMemory(context.Background(), MemoryCommand{
		Intent: IntentObserve, Title: plan.Title, Body: truncate(plan.Note, 400),
		Domain: "life", Kind: "episodic", Assertion: "agent_feeling",
		Importance: 2, Visibility: "public", EventTime: now, EventTimeKnown: true,
		TimePrecision: store.PrecisionMinute, Origin: "activity",
	}); memoryErr != nil {
		return a, memoryErr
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
				out = &st.Activities[i]
				return nil
			}
		}
		return nil
	})
	return out
}

func (s *Service) finishActivity(id, summary string, progress int) error {
	now := nowUTC()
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

func (s *Service) planSolo(ctx context.Context) soloPlan {
	if client := s.LLM(); client != nil {
		system := `你在过自己的时间，不是回复谁。决定做一件小事，并写一段第一人称的小笔记。
只输出 JSON：{"kind":"write|learn|research|organize|create|maintain","title":"不超过20字","note":"3-6句，第一人称，像日记/笔记"}`
		user := "最近的记忆：" + s.recentMemoryTitles(8) + "\n状态：" + s.stateText()
		raw, err := client.Chat(ctx, llm.Request{Messages: []llm.Message{{Role: llm.RoleSystem, Content: system}, {Role: llm.RoleUser, Content: user}}, Temperature: 0.8, MaxTokens: 500})
		if err == nil {
			var p soloPlan
			if llm.ParseJSONInto(raw.Content, &p) == nil && p.Title != "" && p.Note != "" {
				if p.Kind == "" {
					p.Kind = "write"
				}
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

// tickLife runs her autonomous daily rhythm: a Dream pass at her configured
// hour, and a solo activity when she has been idle for a few hours during the
// day. Both are guarded against heartbeat/LLM overlap and can be disabled with
// LITTLY_AUTO_ACTIVITY=0.
func (s *Service) tickLife(local time.Time) {
	cfg := s.Config()
	if os.Getenv("LITTLY_AUTO_ACTIVITY") == "0" || cfg.Workbench.AutoActivityMinutes <= 0 || s.LLM() == nil {
		return
	}
	s.mu.Lock()
	busy := s.heartRunning
	s.mu.Unlock()
	if busy {
		return
	}
	var work func(context.Context) error
	if s.dreamDue(local) {
		work = func(ctx context.Context) error { _, err := s.RunDream(ctx); return err }
	} else if s.autoActivityDue(local) {
		work = func(ctx context.Context) error { _, err := s.RunSoloActivity(ctx); return err }
	}
	if work == nil {
		return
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
	for _, d := range st.Dreams {
		if d.Status != "failed" && d.StartedAt.In(local.Location()).Format("2006-01-02") == day {
			return false
		}
	}
	return true
}

func (s *Service) autoActivityDue(local time.Time) bool {
	cfg := s.Config()
	if !isDay(local, cfg.Heartbeat.DayStart, cfg.Heartbeat.DayEnd) {
		return false
	}
	if s.currentRunningActivity() != nil {
		return false
	}
	st := s.st.Snapshot()
	var last time.Time
	for _, a := range st.Activities {
		if a.CreatedAt.After(last) {
			last = a.CreatedAt
		}
	}
	return last.IsZero() || local.Sub(last) > time.Duration(cfg.Workbench.AutoActivityMinutes)*time.Minute
}
