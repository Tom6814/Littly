package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/felinics/memoh/internal/littly/store"
)

// invalidateMessages makes every derivation that depended on edited, deleted or
// restored messages stale. It is deliberately deterministic and does not try to
// guess semantics: an invalidated memory stays on disk but leaves retrieval
// until Dream rebuilds it from the surviving sources.
func (s *Service) invalidateMessages(ids []string, reason string) error {
	wanted := map[string]bool{}
	for _, id := range ids {
		if strings.TrimSpace(id) != "" {
			wanted[id] = true
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	st := s.st.Snapshot()
	conversations := map[string]bool{}
	for id := range wanted {
		ev, ok, err := s.st.Archive().Event(context.Background(), id)
		if err != nil || !ok {
			continue
		}
		conversations[historySummaryKey(ev.ActorID, ev.ConversationID)] = true
		if s.archivedConversationIsGroup(ev.ActorID, ev.ConversationID) {
			conversations[historySummaryKey("group", ev.ConversationID)] = true
		}
	}
	type revision struct{ old, next store.Memory }
	var changed []revision
	for _, m := range st.Memories {
		if !memoryActive(m) {
			continue
		}
		hit := false
		for _, id := range m.SourceIDs {
			if wanted[id] {
				hit = true
				break
			}
		}
		if !hit && strings.HasPrefix(m.Source, "dream:") {
			for _, id := range strings.Split(strings.TrimPrefix(m.Source, "dream:"), ",") {
				if wanted[strings.TrimSpace(id)] {
					hit = true
					break
				}
			}
		}
		if !hit {
			continue
		}
		original := m
		m.Status = "invalidated"
		m.Uncertainty = strings.TrimSpace(m.Uncertainty + " 来源消息已变更")
		m.UpdatedAt = nowUTC()
		changed = append(changed, revision{old: original, next: m})
	}
	for _, rev := range changed {
		updated := rev.next
		original := rev.old
		if err := s.persistMemory(updated, false, func(current *store.State) error {
			for i := range current.Memories {
				if current.Memories[i].ID != updated.ID {
					continue
				}
				if !reflectMemEqual(current.Memories[i], original) {
					return fmt.Errorf("memory changed; retry required")
				}
				current.Memories[i] = updated
				return nil
			}
			return fmt.Errorf("memory not found")
		}); err != nil {
			return err
		}
	}
	if err := s.st.Mutate(func(current *store.State) error {
		if current.Meta == nil {
			current.Meta = map[string]any{}
		}
		for key := range conversations {
			delete(current.Meta, key)
		}
		// Dream checkpoints are source-revision based. Removing the changed ids
		// makes the next Dream retry them rather than silently skipping.
		if raw, ok := current.Meta["dream_processed"].([]any); ok {
			kept := make([]any, 0, len(raw))
			for _, v := range raw {
				id, _ := v.(string)
				if !wanted[id] {
					kept = append(kept, v)
				}
			}
			current.Meta["dream_processed"] = kept
		}
		sources, _ := current.Meta["dream_sources"].(map[string]any)
		if sources == nil {
			sources = map[string]any{}
		}
		for id := range wanted {
			delete(sources, id)
		}
		current.Meta["dream_sources"] = sources
		// A revised source may sit behind the incremental scan cursor. Reset it
		// so the next Dream pass can reach the edited message.
		current.Meta["dream_scan_seq"] = int64(0)
		stalePeople, _ := current.Meta["derived.stale.people"].(map[string]any)
		if stalePeople == nil {
			stalePeople = map[string]any{}
		}
		for _, m := range st.Memories {
			for _, id := range m.SourceIDs {
				if wanted[id] {
					for _, pid := range m.PeopleIDs {
						stalePeople[pid] = reason
					}
				}
			}
		}
		current.Meta["derived.stale.people"] = stalePeople
		current.Meta["derived.self_stale"] = true
		return nil
	}); err != nil {
		return err
	}
	stale, _ := s.st.Snapshot().Meta["derived.stale.people"].(map[string]any)
	for pid := range stale {
		if err := s.refreshPersonNotes(pid); err != nil {
			return err
		}
	}
	return s.rebuildSelfRecent()
}

// rebuildSelfRecent replaces the derived "最近的变化" section using only public
// memories. It never reads or writes private/relationship material into SELF.
func (s *Service) rebuildSelfRecent() error {
	st := s.st.Snapshot()
	var titles []string
	for i := len(st.Memories) - 1; i >= 0 && len(titles) < 10; i-- {
		m := st.Memories[i]
		if !memoryActive(m) || m.Visibility != "public" || strings.TrimSpace(m.Title) == "" {
			continue
		}
		// The year is kept so a public self-description cannot read as
		// current when the fact is old.
		stamp := "时间未知"
		if memoryEventTimeKnown(m) {
			stamp = formatAbsoluteDate(m.EventTime, s.historyLocation(nil))
		}
		line := "- " + stamp + " " + truncate(m.Title, 220)
		titles = append(titles, line)
	}
	if len(titles) == 0 {
		titles = []string{"- 最近没有要写进公开自述的新事"}
	}
	self, err := s.vault.ReadSelf()
	if err != nil {
		return err
	}
	const heading = "## 最近的变化"
	base := self
	if idx := strings.Index(self, heading); idx >= 0 {
		base = strings.TrimRight(self[:idx], "\n")
	}
	next := strings.TrimRight(base, "\n") + "\n\n" + heading + "\n\n" + strings.Join(titles, "\n") + "\n"
	if strings.TrimSpace(next) == strings.TrimSpace(self) {
		return nil
	}
	if err := s.vault.archiveMemoryVersion("SELF", []byte(self)); err != nil {
		return err
	}
	if err := s.vault.WriteSelf(next); err != nil {
		return err
	}
	return s.st.Mutate(func(current *store.State) error {
		if current.Meta == nil {
			current.Meta = map[string]any{}
		}
		current.Meta["derived.self_stale"] = false
		return nil
	})
}
