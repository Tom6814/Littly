package life

import (
	"time"

	"github.com/felinics/memoh/internal/littly/persona"
)

// IntentionsFromGoals turns open commitments into cheap scheduling candidates.
// It does not ask a model whether a promise matters; a promise she made is
// already important. Gate 2 still decides whether acting on it may interrupt.
func IntentionsFromGoals(goals []persona.Goal, now time.Time) []Intention {
	out := []Intention{}
	for _, goal := range goals {
		if goal.Status != persona.GoalOpen {
			continue
		}
		if goal.Kind == "self_project" {
			// A self-chosen project does not need to interrupt anyone. It is
			// eligible whenever its local backoff has passed, and Gate 2 is not
			// involved because the work itself is silent unless it separately
			// produces an outward message.
			if !goal.DueAt.IsZero() && now.Before(goal.DueAt) {
				continue
			}
			out = append(out, Intention{
				ID: "goal:" + goal.ID, Kind: "self_project", Score: 0.62,
				CanActSilently: true,
			})
			continue
		}
		due := goal.DueAt
		if due.IsZero() {
			switch goal.DueText {
			case "稍后", "回头", "晚点":
				due = goal.CreatedAt.Add(2 * time.Hour)
			default:
				continue
			}
		}
		if now.Before(due) {
			continue
		}
		overdueHours := now.Sub(due).Hours()
		score := 0.72
		if overdueHours > 0 {
			score += overdueHours / 48
		}
		if score > 0.95 {
			score = 0.95
		}
		out = append(out, Intention{
			ID: "goal:" + goal.ID, Kind: "commitment", Score: score,
			RequiresInterrupt: true, Essential: true,
		})
	}
	return out
}
