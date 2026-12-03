package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
)

func TestScheduleRestartRecoversArchiveReceiptWithoutRepeating(t *testing.T) {
	for _, receiptExists := range []bool{false, true} {
		name := "before-archive"
		if receiptExists {
			name = "after-archive"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			first := newServiceAt(t, dir)
			at := first.Now().Add(-time.Minute)
			if err := NewHandler(first).mutateConsole(func(d *consoleState, _ *store.State) error {
				d.Schedules = append(d.Schedules, consoleSchedule{ID: "schedule-interrupted", MessageID: "schedule-reply", BotID: OwnerID, Sender: OwnerID, Channel: "web", Status: "running", FireAt: at, Strictness: 3, Prompt: "do not repeat"})
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if receiptExists {
				if _, err := first.st.AppendMessage(t.Context(), store.Message{ID: "schedule-reply", PeopleID: OwnerID, ConversationID: "web:owner", ConversationType: "private", Channel: "web", Role: "assistant", Content: "already delivered", At: at}); err != nil {
					t.Fatal(err)
				}
			}
			first.Stop()
			second := newServiceAt(t, dir)
			defer second.Stop()
			model := &recordingLLM{responses: []llm.Response{{Content: "must not generate"}}}
			second.SetLLM(model)
			if err := second.RunConsoleSchedules(t.Context()); err != nil {
				t.Fatal(err)
			}
			model.mu.Lock()
			calls := len(model.requests)
			model.mu.Unlock()
			if calls != 0 {
				t.Fatalf("recovered schedule re-executed %d times", calls)
			}
			snapshot := second.st.Snapshot()
			state, err := readConsole(&snapshot)
			if err != nil {
				t.Fatal(err)
			}
			row := state.Schedules[0]
			if receiptExists {
				if row.Status != "fired" || row.FiredAt == nil || row.FailureReason != "" {
					t.Fatalf("archive receipt recovery=%+v", row)
				}
			} else if row.Status != "unknown" || !strings.Contains(row.FailureReason, "interrupted") {
				t.Fatalf("uncertain recovery=%+v", row)
			}
			messages, err := second.st.Messages(t.Context(), store.ArchiveQuery{Ascending: true})
			if err != nil {
				t.Fatal(err)
			}
			want := 0
			if receiptExists {
				want = 1
			}
			if len(messages) != want {
				t.Fatalf("messages=%d want=%d", len(messages), want)
			}
		})
	}
}

func TestScheduleGenerationPersistsStableReplyReceipt(t *testing.T) {
	s := newTestService(t)
	model := &fakeLLM{responses: []llm.Response{{Content: "scheduled receipt"}}}
	s.SetLLM(model)
	if err := NewHandler(s).mutateConsole(func(d *consoleState, _ *store.State) error {
		d.Schedules = append(d.Schedules, consoleSchedule{ID: "due", BotID: OwnerID, Sender: OwnerID, Channel: "web", Status: "pending", Strictness: 3, FireAt: s.Now().Add(-time.Second), Prompt: "say hello"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RunConsoleSchedules(t.Context()); err != nil {
		t.Fatal(err)
	}
	snapshot := s.st.Snapshot()
	state, err := readConsole(&snapshot)
	if err != nil {
		t.Fatal(err)
	}
	row := state.Schedules[0]
	if row.Status != "fired" || row.MessageID == "" {
		t.Fatalf("row=%+v", row)
	}
	ev, ok, err := s.st.Archive().Event(t.Context(), row.MessageID)
	if err != nil || !ok || ev.Content != "scheduled receipt" {
		t.Fatalf("archive receipt ok=%v err=%v event=%+v", ok, err, ev)
	}
}

func TestScheduleCancelledContextDoesNotClaimPendingWork(t *testing.T) {
	s := newTestService(t)
	if err := NewHandler(s).mutateConsole(func(d *consoleState, _ *store.State) error {
		d.Schedules = append(d.Schedules, consoleSchedule{ID: "due", Status: "pending", Strictness: 3, FireAt: s.Now().Add(-time.Second)})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.RunConsoleSchedules(ctx); err == nil {
		t.Fatal("cancelled run accepted")
	}
	snapshot := s.st.Snapshot()
	state, _ := readConsole(&snapshot)
	if state.Schedules[0].Status != "pending" {
		t.Fatal("cancelled run claimed pending work")
	}
}

func TestLegacyRunningScheduleWithoutReceiptBecomesUnknown(t *testing.T) {
	s := newTestService(t)
	if err := NewHandler(s).mutateConsole(func(d *consoleState, _ *store.State) error {
		d.Schedules = append(d.Schedules, consoleSchedule{ID: "legacy-running", Status: "running"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.recoverSchedules(t.Context()); err != nil {
		t.Fatal(err)
	}
	snapshot := s.st.Snapshot()
	state, _ := readConsole(&snapshot)
	if state.Schedules[0].Status != "unknown" {
		t.Fatalf("legacy state=%+v", state.Schedules[0])
	}
}

func TestScheduleRecoveryRejectsUnrelatedArchiveReceipt(t *testing.T) {
	s := newTestService(t)
	if _, err := s.st.AppendMessage(t.Context(), store.Message{ID: "not-a-reply", ConversationID: "web:owner", Channel: "web", PeopleID: OwnerID, Role: "user", Content: "human input", At: s.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := NewHandler(s).mutateConsole(func(d *consoleState, _ *store.State) error {
		d.Schedules = append(d.Schedules, consoleSchedule{ID: "inconsistent", Status: "running", MessageID: "not-a-reply"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.recoverSchedules(t.Context()); err == nil {
		t.Fatal("unrelated event was accepted as delivery proof")
	}
	snapshot := s.st.Snapshot()
	state, _ := readConsole(&snapshot)
	if state.Schedules[0].Status != "running" {
		t.Fatal("inconsistent receipt falsely completed schedule")
	}
}
