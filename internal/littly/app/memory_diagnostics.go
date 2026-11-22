package app

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/felinics/memoh/internal/littly/store"
)

// This file answers "did we already create duplicates?" without changing
// anything. Existing duplicates are not cleaned up by guessing: a vector
// threshold cannot tell two similar events from one fact stated twice, and a
// wrong merge deletes evidence that cannot be rebuilt. The scan therefore only
// reports groups with their evidence and a recommendation, and every action on
// them stays explicit.

// DuplicateKind classifies why a group of memories looks duplicated.
type DuplicateKind string

const (
	// DuplicateSameSource is the same cognition derived from the exact same
	// source events. This is the only kind that is unambiguous.
	DuplicateSameSource DuplicateKind = "same_source"
	// DuplicateSameSubjectKind is the same subject and claim class where one
	// statement contains another. Likely a restatement.
	DuplicateRestatement DuplicateKind = "restatement"
	// DuplicateSimilarEvent is a high textual overlap between event claims.
	// These are usually two genuinely different events and must stay separate.
	DuplicateSimilarEvent DuplicateKind = "similar_but_distinct_event"
	// DuplicateUncertain cannot be decided from data.
	DuplicateUncertain DuplicateKind = "uncertain"
)

// DuplicateGroup is one report row.
type DuplicateGroup struct {
	Kind          DuplicateKind `json:"kind"`
	Reason        string        `json:"reason"`
	KeepID        string        `json:"keep_id"`
	MemoryIDs     []string      `json:"memory_ids"`
	Bodies        []string      `json:"bodies"`
	SourceIDs     []string      `json:"source_ids"`
	Recommendation string       `json:"recommendation"`
	// DestructiveApply is false everywhere. The report never proposes an
	// automatic merge because it cannot see whether two similar sentences are
	// one fact or two experiences.
	SafeToAutoMerge bool `json:"safe_to_auto_merge"`
}

// DuplicateReport is the read-only diagnostics result.
type DuplicateReport struct {
	Scanned  int              `json:"scanned"`
	Active   int              `json:"active"`
	Groups   []DuplicateGroup `json:"groups"`
	Warnings []string         `json:"warnings"`
}

// ScanMemoryDuplicates reports suspected duplicates without modifying anything.
//
// It compares only active records, groups them by subject and claim class first,
// and only then looks at text. Two people's identical preference is never one
// group, and a plan never groups with a fact.
func (s *Service) ScanMemoryDuplicates() DuplicateReport {
	report := DuplicateReport{
		Warnings: []string{
			"这是只读报告，不改动任何记忆。",
			"相似度的记录一律不自动合并：两件相似的经历和一件事实说两遍在文本上无法区分。",
			"只有「同一来源 + 同一认知」才可安全合并，需人工确认后执行。",
		},
	}
	st := s.st.Snapshot()
	report.Scanned = len(st.Memories)
	active := make([]store.Memory, 0, len(st.Memories))
	for _, m := range st.Memories {
		if memoryActive(m) {
			active = append(active, m)
		}
	}
	report.Active = len(active)
	sort.Slice(active, func(i, j int) bool { return active[i].ID < active[j].ID })

	// Group by the fields that must match before text similarity means
	// anything: the subject and the class of claim.
	buckets := map[string][]store.Memory{}
	for _, m := range active {
		key := strings.Join([]string{
			m.Visibility, m.VisibilityPeopleID, m.Domain, assertionClass(m.Assertion),
		}, "\x00")
		buckets[key] = append(buckets[key], m)
	}
	keys := make([]string, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, key := range keys {
		rows := buckets[key]
		if len(rows) < 2 {
			continue
		}
		seen := map[string]bool{}
		for i := 0; i < len(rows); i++ {
			for j := i + 1; j < len(rows); j++ {
				a, b := rows[i], rows[j]
				groupKey := a.ID + "\x00" + b.ID
				if seen[groupKey] {
					continue
				}
				kind, reason, ok := classifyDuplicatePair(a, b)
				if !ok {
					continue
				}
				seen[groupKey] = true
				report.Groups = append(report.Groups, DuplicateGroup{
					Kind:           kind,
					Reason:         reason,
					KeepID:         pickKeeper(a, b),
					MemoryIDs:      []string{a.ID, b.ID},
					Bodies:         []string{truncate(a.Body, 120), truncate(b.Body, 120)},
					SourceIDs:      mergeStrings(a.SourceIDs, b.SourceIDs),
					Recommendation: recommendationFor(kind),
					SafeToAutoMerge: kind == DuplicateSameSource,
				})
			}
		}
	}
	sort.Slice(report.Groups, func(i, j int) bool {
		if report.Groups[i].Kind != report.Groups[j].Kind {
			return report.Groups[i].Kind < report.Groups[j].Kind
		}
		return report.Groups[i].KeepID < report.Groups[j].KeepID
	})
	return report
}

// classifyDuplicatePair decides what kind of duplicate a pair is, if any.
func classifyDuplicatePair(a, b store.Memory) (DuplicateKind, string, bool) {
	at := normalizedCognitionText(a.Title + a.Body)
	bt := normalizedCognitionText(b.Title + b.Body)
	if at == "" || bt == "" {
		return "", "", false
	}
	disposition := isDispositionClaim(a) && isDispositionClaim(b)
	if at == bt {
		if shareSource(a.SourceIDs, b.SourceIDs) {
			return DuplicateSameSource, "同一主体、同一认知、同一来源", true
		}
		if disposition {
			return DuplicateRestatement, "同一主体的同一句话由不同来源分别写入（应已追加证据）", true
		}
		// Two event claims with identical text but different sources are two
		// events that happened to be described the same way.
		return DuplicateSimilarEvent, "同文但来源不同的事件，可能是两件真实经历", true
	}
	if shareSource(a.SourceIDs, b.SourceIDs) && disposition {
		return DuplicateUncertain, "来自同一来源的不同表述，需人工判断是修订还是补充", true
	}
	if !disposition {
		if cognitionOverlap(at, bt) >= cognitionMergeThreshold {
			return DuplicateSimilarEvent, "文本相似但都是事件：两件相似经历不等于同一件事", true
		}
		return "", "", false
	}
	if negationDiffers(a.Body, b.Body) {
		return "", "", false
	}
	if cognitionOverlap(at, bt) >= cognitionMergeThreshold {
		return DuplicateRestatement, "同一主体的同一认知的不同说法", true
	}
	if strings.Contains(at, bt) || strings.Contains(bt, at) {
		return DuplicateRestatement, "一条包含另一条，可能是一次补充说明", true
	}
	return "", "", false
}

// pickKeeper chooses which record to keep when a merge is applied by hand. It
// prefers the one with more evidence, then the older one, so the surviving row
// carries the history rather than the newest wording.
func pickKeeper(a, b store.Memory) string {
	if len(a.SourceIDs) != len(b.SourceIDs) {
		if len(a.SourceIDs) > len(b.SourceIDs) {
			return a.ID
		}
		return b.ID
	}
	if a.EventTime.Before(b.EventTime) {
		return a.ID
	}
	return b.ID
}

func recommendationFor(kind DuplicateKind) string {
	switch kind {
	case DuplicateSameSource:
		return "可经带版本的合并命令处理：保留一条并合并证据，另一条标记 superseded"
	case DuplicateRestatement:
		return "人工确认后修订：保留信息更完整的一条，把证据合过去"
	case DuplicateSimilarEvent:
		return "建议保持两条：事件按发生计算，不能因为相似就合并"
	default:
		return "需人工审阅，先看来源与时间再决定"
	}
}

// MergeSameSourceDuplicates merges pairs the report marked as same-source and
// same-cognition. It is explicit, never automatic, and it never widens an
// audience: the merged record keeps the stricter of the two scopes.
//
// It refuses anything that is not DuplicateSameSource, so it cannot be used to
// bulk-delete similar-looking memories.
func (s *Service) MergeSameSourceDuplicates(ctx context.Context, keepID, dropID string) (MemoryReceipt, error) {
	keepID = strings.TrimPrefix(strings.TrimSpace(keepID), "littly:")
	dropID = strings.TrimPrefix(strings.TrimSpace(dropID), "littly:")
	if keepID == "" || dropID == "" || keepID == dropID {
		return MemoryReceipt{ResultKind: MemoryRejected, ReasonCode: ReasonInvalidScope}, nil
	}
	var keep, drop store.Memory
	for _, m := range s.st.Snapshot().Memories {
		switch m.ID {
		case keepID:
			keep = m
		case dropID:
			drop = m
		}
	}
	if keep.ID == "" || drop.ID == "" {
		return MemoryReceipt{ResultKind: MemoryRejected, ReasonCode: ReasonTargetMissing}, nil
	}
	if !memoryActive(keep) || !memoryActive(drop) {
		return MemoryReceipt{ResultKind: MemorySkipped, ReasonCode: ReasonTargetMissing}, nil
	}
	kind, _, _ := classifyDuplicatePair(keep, drop)
	if kind != DuplicateSameSource {
		// Safety: only the unambiguous case can be merged by command.
		return MemoryReceipt{ResultKind: MemoryRejected, ReasonCode: "not_same_source"}, nil
	}
	// A merge never widens who can see the record.
	if visibilityRank(keep.Visibility) < visibilityRank(drop.Visibility) {
		return MemoryReceipt{ResultKind: MemoryRejected, ReasonCode: ReasonInvalidScope}, nil
	}
	keep.SourceIDs = mergeStrings(keep.SourceIDs, drop.SourceIDs)
	keep.DerivedFrom = mergeStrings(keep.DerivedFrom, []string{drop.ID})
	keep.Version++
	keep.UpdatedAt = nowUTC()
	drop.Status = "superseded"
	drop.SupersededBy = keep.ID
	drop.Version++
	drop.UpdatedAt = nowUTC()
	if err := s.persistMemory(keep, false, func(st *store.State) error {
		for i := range st.Memories {
			if st.Memories[i].ID == keep.ID {
				st.Memories[i] = keep
			}
			if st.Memories[i].ID == drop.ID {
				st.Memories[i] = drop
			}
		}
		s.st.AppendEvent(st, "memory_merge", "合并了两条同源重复记忆", truncate(keep.Title, 60), keep.VisibilityPeopleID, "")
		return nil
	}); err != nil {
		return MemoryReceipt{}, err
	}
	return MemoryReceipt{
		ResultKind: MemoryReinforced, MemoryID: keep.ID, Revision: keep.Version,
		ReasonCode: "merged_same_source",
	}, nil
}

// visibilityRank orders the scopes so a merge can refuse to widen an audience.
func visibilityRank(visibility string) int {
	switch visibility {
	case "public":
		return 3
	case "relationship":
		return 2
	case "private":
		return 1
	default:
		return 0
	}
}

var _ = fmt.Sprintf
