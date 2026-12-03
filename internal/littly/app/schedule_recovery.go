package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/felinics/memoh/internal/littly/store"
)

// Reconcile before starting the service loop. Never requeue an interrupted
// generation: it may already have run side-effecting tools. If the stable reply
// identity exists in the archive, web delivery is durable and can be recovered.
func (s *Service) recoverSchedules(ctx context.Context) error {
	snapshot := s.st.Snapshot()
	d, err := readConsole(&snapshot)
	if err != nil {
		return err
	}
	recovered := map[string]consoleSchedule{}
	for _, row := range d.Schedules {
		if row.Status != "running" {
			continue
		}
		row.Status = "unknown"
		row.FailureReason = "process_interrupted_outcome_unknown"
		if row.MessageID != "" {
			event, exists, err := s.st.Archive().Event(ctx, row.MessageID)
			if err != nil {
				return fmt.Errorf("read schedule receipt: %w", err)
			}
			if exists {
				if event.Role != "assistant" || event.ConversationID != "web:owner" || event.Channel != "web" || strings.TrimSpace(event.Content) == "" {
					return fmt.Errorf("schedule %s has an inconsistent archive receipt", row.ID)
				}
				at := event.OccurredAt
				row.Status = "fired"
				row.FiredAt = &at
				row.FailureReason = ""
			}
		}
		recovered[row.ID] = row
	}
	if len(recovered) == 0 {
		return nil
	}
	return NewHandler(s).mutateConsole(func(current *consoleState, st *store.State) error {
		for i := range current.Schedules {
			old := current.Schedules[i]
			if next, ok := recovered[old.ID]; ok && old.Status == "running" && old.MessageID == next.MessageID {
				current.Schedules[i] = next
				s.st.AppendEvent(st, "schedule_recovery", "预约恢复："+next.Status, next.FailureReason, OwnerID, next.ID)
			}
		}
		return nil
	})
}
