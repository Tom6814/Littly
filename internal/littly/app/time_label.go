package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

// ---------------------------------------------------------------------------
// Absolute labels
// ---------------------------------------------------------------------------

// formatAbsoluteMoment renders an instant as "2026-11-15 14:03" in loc.
//
// The year is always present. A month-only or day-only stamp would make
// "three weeks ago" indistinguishable from "three weeks ago last year".
func formatAbsoluteMoment(t time.Time, loc *time.Location) string {
	if t.IsZero() {
		return ""
	}
	return t.In(loc).Format("2006-01-02 15:04")
}

// formatAbsoluteDate renders an instant as "2026-11-15" in loc.
func formatAbsoluteDate(t time.Time, loc *time.Location) string {
	if t.IsZero() {
		return ""
	}
	return t.In(loc).Format("2006-01-02")
}

// formatTimeLabel renders an instant with the precision it actually has.
//
// A day-precision fact is rendered as a date. An unknown-precision fact is
// rendered as a date too, with the uncertainty stated, rather than being
// given a time that nobody recorded.
func formatTimeLabel(t time.Time, precision string, loc *time.Location) string {
	if t.IsZero() {
		return "时间未知"
	}
	switch precision {
	case store.PrecisionExact, store.PrecisionMinute, "":
		return formatAbsoluteMoment(t, loc)
	case store.PrecisionHour:
		return t.In(loc).Format("2006-01-02 15时")
	case store.PrecisionDay:
		return formatAbsoluteDate(t, loc)
	default:
		return formatAbsoluteDate(t, loc) + "（时间精度未知）"
	}
}

// formatAge renders how long ago an instant was, relative to now.
//
// It is used next to a real date so a stale entry can never read as fresh.
// A clock that moved backwards yields the anomaly, not a negative age.
func formatAge(t time.Time, now time.Time) string {
	if t.IsZero() {
		return "时间未知"
	}
	e := measureSpan(now, t)
	switch e.State {
	case IntervalUnknown:
		return "时间未知"
	case IntervalBackwards:
		return "时间异常"
	default:
		return formatSpan(e.Span) + "前"
	}
}

// ---------------------------------------------------------------------------
// Memory time labels
// ---------------------------------------------------------------------------

// memoryEventTimeKnown reports whether a memory carries a usable event time.
//
// A record time is never promoted to an occurrence time. The precision is the
// authority: a memory whose precision is "unknown" keeps saying that its
// time is unknown instead of borrowing the moment it was written.
func memoryEventTimeKnown(m store.Memory) bool {
	if m.EventTime.IsZero() {
		return false
	}
	if m.EventTimeKnown {
		return true
	}
	if m.TimePrecision == store.PrecisionUnknown {
		return false
	}
	return m.TimePrecision != ""
}

// memoryTimeLabel renders the time facts of a memory for the prompt.
//
// Statement time, event time, plan target time and validity are kept apart:
// a plan's target is not an occurrence, and a plan whose target has passed is
// not a completed fact.
func memoryTimeLabel(m store.Memory, now time.Time, loc *time.Location) string {
	if !memoryEventTimeKnown(m) {
		label := "时间未知"
		if m.TargetTime != nil && !m.TargetTime.IsZero() {
			label += fmt.Sprintf("（计划目标 %s）", formatAbsoluteDate(*m.TargetTime, loc))
		}
		return label
	}
	precision := m.TimePrecision
	if precision == "" {
		precision = store.PrecisionMinute
	}
	label := formatTimeLabel(m.EventTime, precision, loc)
	switch {
	case m.TargetTime != nil && !m.TargetTime.IsZero():
		if m.TargetTime.After(now) {
			label += fmt.Sprintf("（计划目标 %s）", formatAbsoluteDate(*m.TargetTime, loc))
		} else {
			label += fmt.Sprintf("（计划目标 %s，已过期）", formatAbsoluteDate(*m.TargetTime, loc))
		}
	case m.ValidUntil != nil && !m.ValidUntil.IsZero() && !m.ValidUntil.After(now):
		label += fmt.Sprintf("（有效期到 %s，已结束）", formatAbsoluteDate(*m.ValidUntil, loc))
	}
	return label
}

// ---------------------------------------------------------------------------
// Relative expressions
// ---------------------------------------------------------------------------

// relativeTimeHint is a resolved range for a relative time expression in a
// query.
//
// It is used to widen retrieval, never to narrow it. A query that merely
// mentions "yesterday" must not delete every candidate that is not from
// yesterday.
type relativeTimeHint struct {
	Since time.Time
	Until time.Time
}

// relativeTimeHints detects a relative time expression in a query.
//
// The detector is deliberately small and literal. It resolves the expressions
// the agent actually uses in chat and returns the range so the retrieval path
// can add candidates instead of cutting them.
func relativeTimeHints(query string, now time.Time, loc *time.Location) []relativeTimeHint {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil
	}
	local := now.In(loc)
	day := func(offset int) time.Time {
		d := local.AddDate(0, 0, offset)
		return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc)
	}
	hints := []relativeTimeHint{}
	add := func(since, until time.Time) {
		hints = append(hints, relativeTimeHint{Since: since, Until: until})
	}
	switch {
	case strings.Contains(q, "前天"):
		add(day(-2), day(-1))
	case strings.Contains(q, "昨天") || strings.Contains(q, "昨晚"):
		add(day(-1), day(0))
	case strings.Contains(q, "今天") || strings.Contains(q, "刚才"):
		add(day(0), day(1))
	case strings.Contains(q, "上周"):
		add(day(-7), day(-6))
	case strings.Contains(q, "上个月") || strings.Contains(q, "上月"):
		add(local.AddDate(0, -1, 0), local)
	case strings.Contains(q, "上星期") || strings.Contains(q, "上个星期"):
		add(day(-7), day(0))
	}
	return hints
}

// inRelativeRange reports whether an instant falls inside a hinted range.
func inRelativeRange(at time.Time, hints []relativeTimeHint) bool {
	if len(hints) == 0 || at.IsZero() {
		return false
	}
	for _, h := range hints {
		if at.Before(h.Since) {
			continue
		}
		if !h.Until.IsZero() && at.After(h.Until) {
			continue
		}
		return true
	}
	return false
}

// ---------------------------------------------------------------------------
// Instant normalisation
// ---------------------------------------------------------------------------

// normalizeInstant moves an instant into loc without changing the moment.
func normalizeInstant(t time.Time, loc *time.Location) time.Time {
	if t.IsZero() {
		return t
	}
	if loc == nil {
		return t.UTC()
	}
	return t.In(loc)
}

// parseLooseInstant parses a caller-supplied timestamp.
//
// Channel platforms hand out timestamps in several shapes. A value that
// cannot be parsed yields the zero time, which callers must treat as
// "unknown" rather than "now".
func parseLooseInstant(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}
