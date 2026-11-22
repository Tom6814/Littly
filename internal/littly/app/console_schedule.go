package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

type consoleSchedule struct {
	ID            string    `json:"id"`
	BotID         string    `json:"botId"`
	Sender        string    `json:"sender"`
	FireAt        time.Time `json:"fireAt"`
	Tolerance     int       `json:"tolerance"`
	Strictness    int       `json:"strictness"`
	Prompt        string    `json:"prompt"`
	Origin        string    `json:"origin"`
	Status        string    `json:"status"`
	FailureReason string    `json:"failureReason"`
	Channel       string    `json:"channel"`
	// LateDelivery marks a level-2 delivery that missed its window but was
	// still sent, so the lateness can be stated instead of hidden.
	LateDelivery bool       `json:"lateDelivery,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
	FiredAt      *time.Time `json:"firedAt,omitempty"`
}

func (h *Handler) consoleMediaSchedule(c echo.Context, path string) error {
	if strings.HasPrefix(path, "photos") {
		return h.consolePhotos(c, path)
	}
	method := c.Request().Method
	if path == "scheduled-messages" && method == "GET" {
		st := h.svc.st.Snapshot()
		d, err := readConsole(&st)
		if err != nil {
			return consoleInternal(err)
		}
		out := d.Schedules
		if out == nil {
			out = []consoleSchedule{}
		}
		return consoleOK(c, map[string]any{"scheduledMessages": out})
	}
	if path == "scheduled-messages" && method == "POST" {
		row := consoleSchedule{BotID: "owner", Sender: "owner", Strictness: 3, Channel: "web", Origin: "console"}
		if err := consoleBody(c, &row); err != nil {
			return err
		}
		if row.BotID != "owner" || row.Sender != "owner" {
			return consoleError(403)
		}
		if row.Channel != "web" {
			return consoleError(501)
		}
		if row.FireAt.IsZero() || !row.FireAt.After(nowUTC()) || strings.TrimSpace(row.Prompt) == "" || row.Strictness < 1 || row.Strictness > 3 || row.Tolerance < 0 {
			return consoleError(400)
		}
		row.ID = store.NewID("schedule")
		row.CreatedAt = nowUTC()
		row.Status = "pending"
		row.FailureReason = ""
		row.FiredAt = nil
		if err := h.mutateConsole(func(d *consoleState, _ *store.State) error { d.Schedules = append(d.Schedules, row); return nil }); err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"scheduledMessage": row})
	}
	if strings.HasPrefix(path, "scheduled-messages/") {
		id := strings.TrimPrefix(path, "scheduled-messages/")
		var patch map[string]any
		if method == "PATCH" {
			if err := consoleBody(c, &patch); err != nil {
				return err
			}
		} else if method != "DELETE" {
			return consoleError(405)
		}
		var out consoleSchedule
		err := h.mutateConsole(func(d *consoleState, _ *store.State) error {
			for i, row := range d.Schedules {
				if row.ID != id {
					continue
				}
				if row.Status != "pending" && row.Status != "cancelled" {
					return consoleError(409)
				}
				if method == "DELETE" {
					row.Status = "cancelled"
				} else {
					for key := range patch {
						if key != "fireAt" && key != "prompt" && key != "strictness" && key != "tolerance" && key != "status" {
							return consoleError(400)
						}
					}
					if err := mergeConsole(&row, patch); err != nil {
						return consoleError(400)
					}
					if row.Status != "pending" && row.Status != "cancelled" {
						return consoleError(400)
					}
					if row.FireAt.IsZero() || row.Strictness < 1 || row.Strictness > 3 || strings.TrimSpace(row.Prompt) == "" {
						return consoleError(400)
					}
				}
				d.Schedules[i] = row
				out = row
				return nil
			}
			return consoleError(404)
		})
		if err != nil {
			return err
		}
		return consoleOK(c, map[string]any{"scheduledMessage": out})
	}
	return consoleError(501)
}

// RunConsoleSchedules is called by the service loop. Each due item is claimed
// durably before model execution. A failed generation is recorded, never sent.
func (s *Service) RunConsoleSchedules(ctx context.Context) error {
	h := NewHandler(s)
	due := []consoleSchedule{}
	now := nowUTC()
	err := h.mutateConsole(func(d *consoleState, _ *store.State) error {
		for i, row := range d.Schedules {
			if row.Status != "pending" || row.FireAt.After(now) {
				continue
			}
			// The three levels are three different behaviours, not two. Before
			// this, level 1 and level 2 were identical: both dropped the message
			// the moment the window passed.
			//
			//   1 strict  — only deliver inside the window; otherwise it is
			//               missed, because "at 9:00" means 9:00.
			//   2 medium  — deliver late, but say so; the person gets the
			//               message and the lateness is not hidden.
			//   3 loose   — deliver whenever it runs; a promise is better kept
			//               late than silently dropped.
			late := windowExceeded(row, now)
			if late && row.Strictness <= 1 {
				d.Schedules[i].Status = "missed"
				d.Schedules[i].FailureReason = "delivery_window_expired"
				continue
			}
			d.Schedules[i].Status = "running"
			// The flag is part of the record, not just of the in-flight copy:
			// the run's outcome must say whether this delivery was late.
			d.Schedules[i].LateDelivery = late
			row.LateDelivery = late
			due = append(due, row)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, row := range due {
		s.chatMu.Lock()
		text := ""
		var runErr error
		if s.LLM() == nil {
			runErr = consoleError(503)
		} else {
			// A scheduled promise is an automatic delivery, not a human
			// message. The time context says so, and the human baseline stays
			// where it was.
			tc := s.buildTurnTimeContext(TimeContextInput{
				PersonID:         OwnerID,
				ConversationID:   "web:owner",
				Channel:          "web",
				ConversationType: "private",
				ReceivedAt:       s.Now(),
				ReceivedKnown:    true,
				Origin:           store.MessageOriginAuto,
			})
			scope := scopeForChat(OwnerID, OwnerID, "web", "web:owner", "private")
			system := s.PromptForTurn(TurnContext{Scope: scope, Time: tc}, nil, "", "")
			messages := append([]llm.Message{{Role: llm.RoleSystem, Content: system}}, s.chatHistory("owner", 16)...)
			instruction := "现在到了约定时间，请完成这个承诺并直接对对方说：" + row.Prompt
			if row.LateDelivery {
				// A level-2 delivery says it is late. Hiding it would make her
				// claim the moment was met.
				instruction += fmt.Sprintf("\n（已经比约定的 %s 晚了一些。如果你觉得合适，可以在话里自然地承认晚了一点；不要装作准时。）",
					row.FireAt.In(s.historyLocation(nil)).Format("01-02 15:04"))
			}
			messages = append(messages, llm.Message{Role: llm.RoleUser, Content: instruction})
			text, runErr = s.runTools(ctx, messages, s.toolSpecsForScope(scope), &scope, nil)
		}
		if runErr == nil && strings.TrimSpace(text) == "" {
			runErr = consoleError(502)
		}
		if runErr != nil {
			_ = s.ClearBusinessMedia(ctx, "web:owner")
		}
		// The scheduled answer is archived first: the archive is the
		// authority for what was said. Only then is the schedule marked as
		// fired, so a failed archive write leaves the promise pending.
		messageID := ""
		if runErr == nil {
			at := s.Now()
			messageID = store.NewID("msg")
			if _, err := s.st.AppendMessage(ctx, store.Message{
				ID: messageID, ConversationID: "web:owner", ConversationType: "private",
				PeopleID: "owner", Channel: "web", Role: "assistant", Content: text,
				At: at, Direction: "outbound", Origin: store.MessageOriginAuto, TimePrecision: store.PrecisionExact,
			}); err != nil {
				runErr = err
			}
		}
		err = h.mutateConsole(func(d *consoleState, st *store.State) error {
			for i := range d.Schedules {
				if d.Schedules[i].ID != row.ID || d.Schedules[i].Status != "running" {
					continue
				}
				if runErr != nil {
					d.Schedules[i].Status = "failed"
					d.Schedules[i].FailureReason = "generation_failed"
					return nil
				}
				at := s.Now()
				s.ConsumeBusinessMedia(st, "web:owner", messageID)
				d.Schedules[i].Status = "fired"
				d.Schedules[i].FiredAt = &at
				return nil
			}
			return nil
		})
		s.chatMu.Unlock()
		if err != nil {
			return err
		}
	}
	return nil
}

// windowExceeded reports whether a due item is past the window its own settings
// allow.
//
// A tolerance of zero means no window was set. For a strict item that is not the
// same as "no limit": without a window, being late by more than the default
// grace means the moment has passed. Treating zero as "never expires" made the
// strict level behave exactly like the loose one.
func windowExceeded(row consoleSchedule, now time.Time) bool {
	if !row.FireAt.Before(now) {
		return false
	}
	window := time.Duration(row.Tolerance) * time.Second
	if window <= 0 {
		if row.Strictness > 1 {
			return false
		}
		window = defaultStrictGrace
	}
	return now.Sub(row.FireAt) > window
}

// defaultStrictGrace is how far past the moment a strict promise may still be
// delivered when no explicit tolerance was given.
const defaultStrictGrace = 5 * time.Minute
