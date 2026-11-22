package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

// dreamLoc returns the zone the dream pass renders times in.
//
// It is her own configured zone. The dream pass is background work, so it
// never depends on a browser-reported client zone.
func (s *Service) dreamLocation() *time.Location {
	name := s.Person().Timezone
	if name == "" {
		return time.UTC
	}
	if loc, err := time.LoadLocation(name); err == nil {
		return loc
	}
	return time.UTC
}

// dreamTranscriptHeader describes the group and the current clock.
//
// The current time is stated so absolute statements can be placed, but it is
// explicitly not the anchor for a relative date inside an older record.
func (s *Service) dreamTranscriptHeader(group *dreamGroup) string {
	loc := s.dreamLocation()
	now := s.Now().In(loc)
	return fmt.Sprintf("分组：%s / %s / %s\n现在：%s（%s）\n下面每条记录自带时间：记录里的相对日期按那条记录自己的时间理解，不要用“现在”，也不要套用同一批里别的时间。\n",
		group.PeopleID, group.Channel, group.ConversationID,
		now.Format("2006-01-02 15:04:05 Monday"), loc.String())
}

// dreamTimeStamp renders one message's time for the dream transcript.
//
// A record whose occurrence time is unknown says so. An import time is never
// presented as the moment the event happened.
func dreamTimeStamp(m store.Message, loc *time.Location) string {
	at, known := messageInstant(m)
	if !known {
		return "unknown"
	}
	if loc == nil {
		loc = time.UTC
	}
	return at.In(loc).Format("2006-01-02 15:04:05 -0700")
}

// normalizePrecision maps a model-supplied precision onto a known class.
//
// An unknown value stays unknown: precision is never upgraded by guesswork.
func normalizePrecision(raw string) string {
	switch strings.TrimSpace(raw) {
	case store.PrecisionExact:
		return store.PrecisionExact
	case store.PrecisionMinute:
		return store.PrecisionMinute
	case store.PrecisionHour:
		return store.PrecisionHour
	case store.PrecisionDay:
		return store.PrecisionDay
	case store.PrecisionUnknown:
		return store.PrecisionUnknown
	case "":
		return ""
	default:
		return store.PrecisionUnknown
	}
}

// parseDreamTime parses an explicit date from an extraction.
//
// The second return value is the precision the string itself implies. A value
// that cannot be parsed is not guessed at.
func parseDreamTime(raw string, loc *time.Location) (time.Time, string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, "", false
	}
	if loc == nil {
		loc = time.UTC
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC(), store.PrecisionExact, true
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, raw, loc); err == nil {
			if layout == "2006-01-02" {
				return t, store.PrecisionDay, true
			}
			return t, store.PrecisionMinute, true
		}
	}
	return time.Time{}, "", false
}

// dreamEventTime resolves the timing of one extracted memory.
//
// The base instant is the record the fact came from, so a relative date in
// that record is read against that record's own moment. An explicit date
// from the extraction wins when it can be placed, and the precision that
// comes with it is kept. A plan keeps the statement time as its event time
// and carries the promised date as a target, because a plan is not an
// occurrence.
//
// The returned known flag is false when no occurrence time can be established
// at all. In that case the memory keeps saying that its time is unknown
// instead of borrowing a record time.
func dreamEventTime(explicit, targetRaw, precisionRaw, assertion string, sourceIDs []string, msgs []store.Message, loc *time.Location) (time.Time, string, *time.Time, bool) {
	precision := normalizePrecision(precisionRaw)
	target, targetPrecision, targetKnown := parseDreamTime(targetRaw, loc)
	var targetTime *time.Time
	if targetKnown {
		t := target
		targetTime = &t
		if precision == "" {
			precision = store.PrecisionDay
		}
		_ = targetPrecision
	}
	// Base instant: the first source record that has a known instant.
	var base time.Time
	for _, id := range sourceIDs {
		for _, m := range msgs {
			if m.ID != id {
				continue
			}
			if at, ok := messageInstant(m); ok {
				base = at
				break
			}
		}
		if !base.IsZero() {
			break
		}
	}
	explicitAt, explicitPrecision, explicitKnown := parseDreamTime(explicit, loc)
	isPlan := assertion == "plan" || assertion == "promise"
	switch {
	case isPlan:
		// The event time of a plan is when the plan was stated.
		if base.IsZero() {
			if explicitKnown {
				return explicitAt, store.PrecisionDay, targetTime, true
			}
			return time.Time{}, store.PrecisionUnknown, targetTime, false
		}
		return base, store.PrecisionMinute, targetTime, true
	case explicitKnown:
		if precision == "" || precision == store.PrecisionUnknown {
			precision = explicitPrecision
		}
		return explicitAt, precision, targetTime, true
	case base.IsZero():
		return time.Time{}, store.PrecisionUnknown, targetTime, false
	default:
		if precision == "" || precision == store.PrecisionUnknown {
			precision = store.PrecisionMinute
		}
		return base, precision, targetTime, true
	}
}
