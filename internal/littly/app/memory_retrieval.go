package app

import (
	"math"
	"sort"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

type memoryHit struct {
	Memory store.Memory
	Rel    float64
	Imp    float64
	Rec    float64
	Score  float64
	Lex    int
	Vec    int
}

func viewerFromString(viewer string) Viewer {
	switch viewer {
	case AgentSelfID:
		return Viewer{Kind: "self", Internal: true}
	case "":
		return Viewer{}
	default:
		return Viewer{Kind: "person", PersonID: viewer}
	}
}

func memoryHalfLife(m store.Memory) float64 {
	switch m.Kind {
	case "reflection":
		return 30
	case "social":
		return 7
	}
	switch m.Domain {
	case "feelings":
		return 3
	case "plans":
		return 7
	case "life":
		return 14
	case "thoughts":
		return 30
	case "routines":
		return 45
	case "knowledge":
		return 90
	default:
		return 30
	}
}

func memoryText(m store.Memory) string {
	return strings.ToLower(m.Title + "\n" + m.Body + "\n" + m.Emotion)
}

func memoryLexical(m store.Memory, query string, tokens []string) float64 {
	if strings.TrimSpace(query) == "" {
		return 0
	}
	hay := memoryText(m)
	rel := 0.0
	if q := strings.ToLower(strings.TrimSpace(query)); q != "" && strings.Contains(hay, q) {
		rel += 1
	}
	for _, token := range tokens {
		if len([]rune(token)) < 2 {
			continue
		}
		if strings.Contains(hay, token) {
			rel += 0.15
		}
	}
	if rel > 1.5 {
		rel = 1.5
	}
	return rel
}

// collectMemoryCandidates performs permission filtering before any truncation. The
// score is 0.55 relevance + 0.25 importance + 0.20 recency; recency uses a
// per-kind/domain half-life.
func (s *Service) collectMemoryHits(query string, viewer Viewer) []memoryHit {
	return s.collectMemoryCandidates(query, viewer, false)
}

// collectMemoryHitsInRange collects hits restricted to an event-time window.
//
// The window is applied after the permission check, so it can only narrow
// what the viewer may already see.
func (s *Service) collectMemoryHitsInRange(query string, viewer Viewer, since, until time.Time) []memoryHit {
	hits := s.collectMemoryCandidates(query, viewer, true)
	out := hits[:0]
	for _, h := range hits {
		if !memoryEventTimeKnown(h.Memory) {
			continue
		}
		if !since.IsZero() && h.Memory.EventTime.Before(since) {
			continue
		}
		if !until.IsZero() && h.Memory.EventTime.After(until) {
			continue
		}
		out = append(out, h)
	}
	return out
}

func (s *Service) collectMemoryCandidates(query string, viewer Viewer, includeUnrelated bool) []memoryHit {
	cfg := s.Config().Memory
	now := s.Now()
	tokens := tokenize(query)
	st := s.st.Snapshot()
	hits := make([]memoryHit, 0, len(st.Memories))
	for _, m := range st.Memories {
		if !viewer.Allows(m) {
			continue
		}
		rel := memoryLexical(m, query, tokens)
		ageDays := now.Sub(m.EventTime).Hours() / 24
		if ageDays < 0 {
			ageDays = 0
		}
		rec := math.Pow(0.5, ageDays/memoryHalfLife(m))
		imp := float64(m.Importance) / 5
		score := cfg.RelevanceW*rel + cfg.ImportanceW*imp + cfg.RecencyW*rec
		// Lexical retrieval skips unrelated old memories. Semantic retrieval
		// needs the full visible candidate pool so a synonym can still surface.
		if !includeUnrelated && rel == 0 && query != "" {
			if now.Sub(m.RecordTime) > 72*time.Hour || m.Importance < 4 {
				continue
			}
		}
		hits = append(hits, memoryHit{Memory: m, Rel: rel, Imp: imp, Rec: rec, Score: score})
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score == hits[j].Score {
			if hits[i].Memory.Importance != hits[j].Memory.Importance {
				return hits[i].Memory.Importance > hits[j].Memory.Importance
			}
			return hits[i].Memory.ID < hits[j].Memory.ID
		}
		return hits[i].Score > hits[j].Score
	})
	for i := range hits {
		hits[i].Lex = i + 1
	}
	return hits
}

func nearDuplicateMemory(a, b store.Memory) bool {
	normalize := func(s string) string {
		s = strings.ToLower(strings.TrimSpace(s))
		s = strings.Join(strings.Fields(s), " ")
		return s
	}
	at, bt := normalize(a.Title), normalize(b.Title)
	ab, bb := normalize(a.Body), normalize(b.Body)
	if at == bt && ab == bb {
		return true
	}
	if len(ab) >= 24 && len(bb) >= 24 && (ab == bb || strings.Contains(ab, bb) || strings.Contains(bb, ab)) {
		return true
	}
	return false
}

// finalizeMemoryHits applies diversity and a character budget after ACL
// filtering. Recent life is kept as a supplement, but never bypasses ACL.
func finalizeMemoryHits(hits []memoryHit, limit, charBudget int) []store.Memory {
	if limit <= 0 {
		limit = 12
	}
	if charBudget <= 0 {
		charBudget = 1200
	}
	out := make([]store.Memory, 0, limit)
	domainCount := map[string]int{}
	peopleCount := map[string]int{}
	used := 0
	add := func(m store.Memory) bool {
		if len(out) >= limit {
			return false
		}
		size := len([]rune(m.Title + m.Body))
		if size > charBudget-used && len(out) > 0 {
			return false
		}
		for _, existing := range out {
			if nearDuplicateMemory(existing, m) {
				return false
			}
		}
		if domainCount[m.Domain] >= 4 {
			return false
		}
		for _, pid := range m.PeopleIDs {
			if peopleCount[pid] >= 4 {
				return false
			}
		}
		if size > charBudget-used {
			size = charBudget - used
		}
		used += size
		out = append(out, m)
		domainCount[m.Domain]++
		for _, pid := range m.PeopleIDs {
			peopleCount[pid]++
		}
		return true
	}
	for _, hit := range hits {
		if !add(hit.Memory) && len(out) >= limit {
			break
		}
	}
	return out
}

func (s *Service) retrieveMemoriesForVisible(query string, viewer Viewer, limit int) []store.Memory {
	if limit <= 0 {
		limit = s.Config().Memory.RetrievalTopK
	}
	hits := s.collectMemoryHits(query, viewer)
	return finalizeMemoryHits(hits, limit, s.Config().Memory.RetrievalChars)
}

// recentLifeForViewer supplements related retrieval with a small number of
// recent visible life events. It never includes private/relationship material
// that the viewer cannot see.
func (s *Service) recentLifeForViewer(viewer Viewer, limit int) []store.Memory {
	if limit <= 0 {
		return nil
	}
	st := s.st.Snapshot()
	cutoff := s.Now().Add(-72 * time.Hour)
	var out []store.Memory
	for i := len(st.Memories) - 1; i >= 0 && len(out) < limit; i-- {
		m := st.Memories[i]
		if !viewer.Allows(m) || m.EventTime.Before(cutoff) {
			continue
		}
		if m.Domain != "life" && m.Domain != "feelings" {
			continue
		}
		out = append(out, m)
	}
	return out
}
