package server

import (
	"context"
	"strings"

	"github.com/felinics/memoh/internal/littly/brain"
	"github.com/felinics/memoh/internal/littly/tools"
)

// lazyToolSelector keeps core self-state capability available while preventing
// plugin schema count from becoming a per-turn prompt tax. Visibility is not
// authority: GuardedExecutor still enforces risk, approval and rate limits.
type lazyToolSelector struct {
	registry *tools.Registry
	core     []string
	max      int
	refresh  func()
}

func (s lazyToolSelector) SelectTools(ctx context.Context, input brain.IncomingMessage) []tools.Spec {
	if s.refresh != nil {
		s.refresh()
	}
	if s.registry == nil {
		return nil
	}
	max := s.max
	if max <= 0 {
		max = 4
	}
	names := append([]string{}, s.core...)
	content := strings.ToLower(input.Content)
	for _, entry := range s.registry.Catalog() {
		if containsString(names, entry.Name) {
			continue
		}
		if strings.Contains(content, strings.ToLower(entry.Name)) || toolSemanticMatch(content, entry) {
			names = append(names, entry.Name)
		}
		if len(names) >= max {
			break
		}
	}
	return s.registry.SpecsForNames(names)
}

func toolSemanticMatch(content string, entry tools.CatalogEntry) bool {
	summary := strings.ToLower(entry.Summary)
	for _, word := range strings.FieldsFunc(content, func(r rune) bool {
		return r == ' ' || r == '，' || r == '。' || r == '、' || r == ',' || r == '.' || r == '？' || r == '?'
	}) {
		if len([]rune(word)) >= 2 && strings.Contains(summary, word) {
			return true
		}
	}
	if strings.Contains(content, "搜索") || strings.Contains(content, "查一下") || strings.Contains(content, "读取") {
		return entry.SideEffect == tools.SideEffectRead || entry.SideEffect == tools.SideEffectNetwork
	}
	if strings.Contains(content, "写入") || strings.Contains(content, "保存文件") {
		return entry.SideEffect == tools.SideEffectWrite
	}
	return false
}

func containsString(items []string, needle string) bool {
	for _, item := range items {
		if item == needle {
			return true
		}
	}
	return false
}
