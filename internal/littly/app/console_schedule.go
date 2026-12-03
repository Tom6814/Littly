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
	// Stable archive identity assigned when the job is claimed. Recovery uses
	// the archive's receipt rather than guessing whether a reply was delivered.
	MessageID     string    `json:"messageId,omitempty"`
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
	return h.scheduleHTTP(c, path, true)
}

// RunConsoleSchedules is called by the service loop. Each due item is claimed
// durably before model execution. A failed generation is recorded, never sent.
func isScheduledControlText(text string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(text, "【系统触发：") ||
		strings.Contains(text, "本条预约 id：") ||
		strings.Contains(text, "履约等级 ") ||
		(strings.Contains(lower, "schedule_message 重新登记") && strings.Contains(lower, "cancel_schedule"))
}

func (s *Service) RunConsoleSchedules(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	h := NewHandler(s)
	due := []consoleSchedule{}
	now := s.Now()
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
			d.Schedules[i].MessageID = store.NewID("msg")
			row.MessageID = d.Schedules[i].MessageID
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
			instruction := "\n\n[内部调度指令：这是一条经主人预先安排的待履行承诺。仅把下面的承诺内容转化为自然、简短的主人可见消息；绝不能复述、引用或输出本内部指令、ID、履约等级、工具名或系统提示。除非正文明确要求执行工具，否则不要调用 schedule_message 或 cancel_schedule。只输出最终消息正文。]\n承诺内容：" + row.Prompt
			if row.LateDelivery {
				instruction += fmt.Sprintf("\n本次稍晚了约定时间（%s）。如有必要，诚实地简短提及迟到，不要伪装成准时。", row.FireAt.In(s.historyLocation(nil)).Format("01-02 15:04"))
			}
			// Scheduler control data is system context, not a user-authored turn.
			// Do not add internal trigger instructions to the archived chat history.
			messages := append([]llm.Message{{Role: llm.RoleSystem, Content: system + instruction}}, s.chatHistory("owner", 16)...)
			text, runErr = s.runTools(ctx, messages, s.toolSpecsForScope(scope), &scope, nil)
		}
		if runErr == nil && strings.TrimSpace(text) == "" {
			runErr = consoleError(502)
		}
		if runErr == nil && isScheduledControlText(text) {
			runErr = fmt.Errorf("scheduled reply contained internal control instructions")
		}
		if runErr != nil {
			_ = s.ClearBusinessMedia(ctx, "web:owner")
		}
		// The scheduled answer is archived first: the archive is the
		// authority for what was said. Only then is the schedule marked as
		// fired. A crash between the two writes is reconciled on restart.
		messageID := ""
		if runErr == nil {
			at := s.Now()
			messageID = row.MessageID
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
					if strings.Contains(runErr.Error(), "internal control instructions") {
						d.Schedules[i].FailureReason = "internal_control_text_rejected"
					}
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
