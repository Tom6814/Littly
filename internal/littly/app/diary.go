package app

import (
	"context"
	"errors"

	"github.com/felinics/memoh/internal/littly/store"
)

// The diary is one of her records, but the console and the native page must not
// grow two divergent serializers. These helpers are the single source both
// surfaces use.

func diaryView(d store.Diary) map[string]any {
	return map[string]any{
		"id": d.ID, "botId": "owner", "date": d.Day, "content": d.Content,
		"mood": d.Mood, "createdAt": d.At,
	}
}

// diaries returns the newest first, bounded like the console list.
func (s *Service) diaries(limit int) []map[string]any {
	st := s.st.Snapshot()
	if limit <= 0 || limit > 200 {
		limit = 60
	}
	out := make([]map[string]any, 0, limit)
	for i := len(st.Diaries) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, diaryView(st.Diaries[i]))
	}
	return out
}

func (s *Service) diary(id string) (map[string]any, bool) {
	for _, d := range s.st.Snapshot().Diaries {
		if d.ID == id {
			return diaryView(d), true
		}
	}
	return nil, false
}

// writeDiary asks for today's entry. It never invents content: without a model
// it refuses, and when today's entry already exists it says so.
var errNoModel = errors.New("model is not configured")

func (s *Service) writeDiary(ctx context.Context) (bool, error) {
	if s.LLM() == nil {
		return false, errNoModel
	}
	day := s.LocalNow().Format("2006-01-02")
	for _, d := range s.st.Snapshot().Diaries {
		if d.Day == day {
			return true, nil
		}
	}
	if _, err := s.RunDream(ctx); err != nil {
		return false, err
	}
	return false, nil
}

func (s *Service) deleteDiary(id string) (bool, error) {
	found := false
	err := s.st.Mutate(func(st *store.State) error {
		for i, d := range st.Diaries {
			if d.ID == id {
				st.Diaries = append(st.Diaries[:i], st.Diaries[i+1:]...)
				found = true
				return nil
			}
		}
		return nil
	})
	return found, err
}
