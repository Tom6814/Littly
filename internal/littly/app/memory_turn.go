package app

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

func (s *Service) memoriesForTurn(ctx context.Context, query, viewer string, limit int) ([]store.Memory, error) {
	return s.memoriesForScope(ctx, query, time.Time{}, time.Time{}, viewerFromString(viewer), limit)
}

// memoriesForScope returns the visible memories for one turn.
//
// An explicit time range selects by event time and keeps every visible memory
// inside that range, so a caller can ask about a window without the lexical
// matcher deciding what is relevant. A relative expression in the query only
// adds candidates: it never removes them, so mentioning "yesterday" cannot
// silently discard everything else.
//
// The permission check is applied before any time filter in every path.
func (s *Service) memoriesForScope(ctx context.Context, query string, since, until time.Time, viewer Viewer, limit int) ([]store.Memory, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var out []store.Memory
	if since.IsZero() && until.IsZero() {
		cfg := s.Config().Memory
		var err error
		out, err = s.retrieveMemoriesSemanticScoped(ctx, query, viewer, limit, SemanticMemoryConfig{Provider: cfg.EmbeddingProvider, BaseURL: cfg.EmbeddingBaseURL, Model: cfg.EmbeddingModel, APIKeyEnv: cfg.EmbeddingAPIKeyEnv})
		if err != nil {
			if ctx.Err() != nil {
				return nil, err
			}
			out = finalizeMemoryHits(s.collectMemoryHits(query, viewer), limit, cfg.RetrievalChars)
		}
		// A relative time expression in the query widens the candidate pool.
		// It never narrows it.
		for _, hint := range s.relativeTimeHintsFor(query) {
			for _, m := range s.memoriesInRange(viewer, hint.Since, hint.Until, limit) {
				out = appendUniqueMemory(out, m)
			}
		}
	} else {
		out = finalizeMemoryHits(s.collectMemoryHitsInRange(query, viewer, since, until), limit, s.Config().Memory.RetrievalChars)
	}
	// Resident layer: at least a couple of recent visible life events, without
	// ever bypassing ACL. They come after related memories and share the budget.
	for _, m := range s.recentLifeForViewer(viewer, 2) {
		out = appendUniqueMemory(out, m)
	}
	if len(out) > limit && limit > 0 {
		out = out[:limit]
	}
	return out, nil
}

// appendUniqueMemory appends a memory that is not already present.
func appendUniqueMemory(list []store.Memory, m store.Memory) []store.Memory {
	for _, existing := range list {
		if existing.ID == m.ID {
			return list
		}
	}
	return append(list, m)
}

// relativeTimeHintsFor resolves the relative time expressions in a query.
func (s *Service) relativeTimeHintsFor(query string) []relativeTimeHint {
	return relativeTimeHints(query, s.Now(), s.historyLocation(nil))
}

// memoriesInRange returns the visible memories whose event time falls inside
// a window. ACL is applied first; the window only narrows what the viewer may
// already see.
func (s *Service) memoriesInRange(viewer Viewer, since, until time.Time, limit int) []store.Memory {
	if limit <= 0 {
		limit = 8
	}
	st := s.st.Snapshot()
	var out []store.Memory
	for i := len(st.Memories) - 1; i >= 0 && len(out) < limit; i-- {
		m := st.Memories[i]
		if !viewer.Allows(m) {
			continue
		}
		if !memoryEventTimeKnown(m) {
			continue
		}
		at := m.EventTime
		if !since.IsZero() && at.Before(since) {
			continue
		}
		if !until.IsZero() && at.After(until) {
			continue
		}
		out = append(out, m)
	}
	return out
}

// correctMemory creates a corrected revision and supersedes the old one instead
// of silently overwriting it. Both revisions remain on disk for history.
// correctMemory is the older entry point of the correction path. It now
// delegates to the one command service, so there is a single revision
// implementation instead of two that can drift apart.
func (s *Service) correctMemory(oldID, title, body, reason string) (string, error) {
	oldID = strings.TrimPrefix(strings.TrimSpace(oldID), "littly:")
	if oldID == "" {
		return "", fmt.Errorf("old memory id required")
	}
	receipt, err := s.SubmitMemory(context.Background(), MemoryCommand{
		Intent: IntentCorrect, Title: title, Body: body,
		TargetMemoryID: oldID, Origin: "correction",
	})
	if err != nil {
		return "", err
	}
	switch receipt.ResultKind {
	case MemoryRevised:
		return receipt.MemoryID, nil
	case MemoryRejected:
		return "", fmt.Errorf("%s", receipt.ReasonCode)
	default:
		return "", fmt.Errorf("memory is already inactive")
	}
}

func sortMemoriesByEvent(ms []store.Memory) {
	sort.SliceStable(ms, func(i, j int) bool { return ms[i].EventTime.After(ms[j].EventTime) })
}
