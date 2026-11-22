package app

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/felinics/memoh/internal/littly/store"
)

func (s *Service) addMemory(m store.Memory) (store.Memory, error) {
	now := s.Now()
	if m.ID == "" {
		m.ID = store.NewID("mem")
	}
	if m.RecordTime.IsZero() {
		m.RecordTime = now
	}
	if m.KnownTime.IsZero() {
		m.KnownTime = now
	}
	if m.EventTime.IsZero() && m.TimePrecision != store.PrecisionUnknown {
		// A record time is not an occurrence time. When the caller did not
		// supply an event time and did not say the time is unknown, the
		// memory keeps saying so instead of borrowing the moment it was
		// written.
		m.EventTime = now
		m.EventTimeKnown = false
		m.TimePrecision = store.PrecisionUnknown
	}
	if m.TimePrecision == "" {
		m.TimePrecision = store.PrecisionMinute
	}
	if m.Importance < 1 || m.Importance > 5 {
		m.Importance = 3
	}
	if err := normalizeMemoryScope(&m); err != nil {
		return m, err
	}
	if m.Domain == "" {
		m.Domain = "life"
	}
	if !contains([]string{"life", "feelings", "thoughts", "plans", "knowledge", "routines"}, m.Domain) {
		return m, fmt.Errorf("invalid memory domain")
	}
	if m.ID == "." || m.ID == ".." || strings.ContainsAny(m.ID, "/\\\\") {
		return m, fmt.Errorf("invalid memory id")
	}
	if m.Kind == "" {
		m.Kind = "episodic"
	}
	if m.Source == "" {
		m.Source = "conversation"
	}
	path, err := s.vault.safePath(s.vault.MemoryPath(m))
	if err != nil {
		return m, err
	}
	m.VaultPath = path
	// Same source, same title, different body is a conflict, not a silent
	// overwrite. The new row records the disagreement; the old row stays.
	for _, existing := range s.st.Snapshot().Memories {
		if !memoryActive(existing) || existing.Domain != m.Domain || existing.Title != m.Title || existing.Body == m.Body {
			continue
		}
		overlap := false
		for _, id := range existing.SourceIDs {
			if contains(m.SourceIDs, id) {
				overlap = true
				break
			}
		}
		if overlap {
			m.ConflictWith = appendUnique(m.ConflictWith, existing.ID)
		}
	}
	err = s.persistMemory(m, false, func(st *store.State) error {
		for _, existing := range st.Memories {
			if existing.ID == m.ID {
				return fmt.Errorf("memory already exists")
			}
		}
		st.Memories = append(st.Memories, m)
		s.st.AppendEvent(st, "memory", "记住："+m.Title, "", "", "")
		return nil
	})
	return m, err
}

func (s *Service) addDiary(content, mood, summary string) (store.Diary, error) {
	now := nowUTC()
	d := store.Diary{ID: store.NewID("diary"), Day: s.LocalNow().Format("2006-01-02"), Content: content, Mood: mood, Summary: summary, At: now}
	err := s.st.Mutate(func(st *store.State) error {
		st.Diaries = append(st.Diaries, d)
		s.st.AppendEvent(st, "diary", "写了一篇日记", truncate(summary, 60), "", "")
		return nil
	})
	return d, err
}

// recentMessages returns the newest messages of one person, oldest first.
func (s *Service) recentMessages(peopleID string, limit int) []store.Message {
	q := store.ArchiveQuery{Limit: limit, Roles: []string{"user", "assistant"}}
	if peopleID != "" {
		q.ActorID = peopleID
	}
	out := s.archiveMessages(q)
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func jsonResult(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
