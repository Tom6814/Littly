package app

import (
	"context"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/store"
)

func TestInboundResumesPausedHeartbeat(t *testing.T) {
	s := newTestService(t)
	s.paused = true
	if _, err := s.HandleChat(context.Background(), "你好"); err != nil {
		t.Fatal(err)
	}
	if s.paused {
		t.Fatal("inbound did not resume")
	}
}
func TestOutboxFailedDeliveryIsNotSent(t *testing.T) {
	s := newTestService(t)
	o := store.Outbox{ID: "failed", PeopleID: "unknown-person", Channel: "telegram", ConversationRef: "tg:test", Status: "queued", DueAt: time.Now().Add(-time.Minute), Payload: "test"}
	if err := s.st.Mutate(func(st *store.State) error { st.Outbox = append(st.Outbox, o); return nil }); err != nil {
		t.Fatal(err)
	}
	s.sendOutbox(o)
	st := s.st.Snapshot()
	if st.Outbox[0].Status != "failed" || st.Outbox[0].SentAt != nil {
		t.Fatalf("false success %+v", st.Outbox[0])
	}
}
func TestConfigChangeDoesNotResurrectOldModel(t *testing.T) {
	s := newTestService(t)
	s.SetLLM(&inspectingLLM{})
	if err := s.UpdateConfig(func(c *config.Config) {
		c.Brain.APIKey = ""
		c.Brain.APIKeyEnv = "NONEXISTENT_TEST_LITTLY_KEY"
		c.Brain.Model = "changed-model"
	}); err != nil {
		t.Fatal(err)
	}
	if s.LLM() != nil {
		t.Fatal("invalid config retained previous client")
	}
}
