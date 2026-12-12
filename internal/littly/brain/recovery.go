package brain

import (
	"context"
	"time"

	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/store"
)

// TurnRecovery marks orphaned processing turns as interrupted. It is intended
// for startup/recovery paths where no in-process worker can still own them.
type TurnRecovery struct {
	store   store.EventStore
	clock   kernel.Clock
	timeout time.Duration
}

func NewTurnRecovery(eventStore store.EventStore, clock kernel.Clock, timeout time.Duration) *TurnRecovery {
	if eventStore == nil || clock == nil {
		panic("brain: turn recovery requires store and clock")
	}
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	return &TurnRecovery{store: eventStore, clock: clock, timeout: timeout}
}

func (r *TurnRecovery) RecoverInterrupted(ctx context.Context, personID string, limit int) (int, error) {
	if limit <= 0 {
		limit = 100
	}
	turns, err := r.store.Turns(ctx, store.TurnQuery{PersonID: personID, Status: store.TurnProcessing, Limit: limit, Ascending: true})
	if err != nil {
		return 0, err
	}
	now := r.clock.Now()
	recovered := 0
	for _, turn := range turns {
		if now.Sub(turn.StartedAt) < r.timeout {
			continue
		}
		finished := now
		turn.Status = store.TurnInterrupted
		turn.FinishedAt = &finished
		turn.FailureClass = store.FailureCancelled
		turn.FailureMessage = "process stopped while the turn was open"
		if err := r.store.WithTx(ctx, func(tx store.StoreTx) error { return tx.PutTurn(turn) }); err != nil {
			return recovered, err
		}
		recovered++
	}
	return recovered, nil
}
