package memory

import (
	"context"
	"strings"
)

// RecallSource is implemented by both projected and raw lexical recallers.
type RecallSource interface {
	Recall(ctx context.Context, query RecallQuery) ([]RecallItem, error)
}

// HybridRecaller prefers consolidated memory and uses raw source-event recall
// only to fill gaps. This lets the runtime stay useful before/while Dream has
// consolidated a new batch without making raw transcript noise the default.
type HybridRecaller struct {
	primary  RecallSource
	fallback RecallSource
}

func NewHybridRecaller(primary, fallback RecallSource) *HybridRecaller {
	if primary == nil {
		panic("memory: nil primary recaller")
	}
	return &HybridRecaller{primary: primary, fallback: fallback}
}

func (r *HybridRecaller) Recall(ctx context.Context, query RecallQuery) ([]RecallItem, error) {
	limit := query.Limit
	if limit <= 0 {
		limit = 8
	}
	items, err := r.primary.Recall(ctx, query)
	if err != nil {
		return nil, err
	}
	if r.fallback == nil || len(items) >= limit {
		return items, nil
	}
	remaining := query
	remaining.Limit = limit
	raw, err := r.fallback.Recall(ctx, remaining)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, item := range items {
		seen[normalizeForDedupe(item.Text)] = true
	}
	for _, item := range raw {
		key := normalizeForDedupe(item.Text)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		items = append(items, item)
		if len(items) >= limit {
			break
		}
	}
	return items, nil
}

func normalizeForDedupe(text string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(text))), " ")
}
