package life

// Intention is one cheaply appraised unit of possible work. Model calls are
// not needed to construct or rank intentions; they happen only after the loop
// commits to acting.
type Intention struct {
	ID                string
	Kind              string
	Score             float64
	RequiresInterrupt bool
	// CanActSilently means the work itself may proceed even when Gate 2 refuses
	// to spend a person's attention; the outward interruption remains suppressed.
	CanActSilently bool
	// Essential work may continue under budget pressure. User-initiated
	// conversation never depends on this background budget path.
	Essential bool
	// AllowedActivities optionally constrains when this work may run. Empty means
	// every activity state may consider it.
	AllowedActivities []Activity
}

type Decision struct {
	Act       bool
	Intention Intention
	Reason    string
}

const ReasonBelowActThreshold = "below_act_threshold"

// Decide commits to at most one intention (SPEC §7.2). Ties are stable so a
// trace replay over the same candidates chooses the same work. Because this
// function is pure and cheap, APPRAISE/DECIDE need no model call (SPEC §7.3).
func Decide(candidates []Intention, actThreshold float64) Decision {
	best := Intention{}
	found := false
	for _, candidate := range candidates {
		if candidate.Score < actThreshold {
			continue
		}
		if !found || candidate.Score > best.Score {
			best = candidate
			found = true
		}
	}
	if !found {
		return Decision{Reason: ReasonBelowActThreshold}
	}
	return Decision{Act: true, Intention: best}
}
