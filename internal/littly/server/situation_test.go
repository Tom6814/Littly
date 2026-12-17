package server

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/social"
)

func TestSituationIncludesMultipleSocialParticipantsWithoutFlatteningThem(t *testing.T) {
	store, err := social.OpenSQLiteStore(filepath.Join(t.TempDir(), "social.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Date(2026, 4, 4, 20, 0, 0, 0, time.UTC)
	for _, person := range []social.Person{
		{ID: "person-a", InstanceID: "littly", DisplayName: "小安", Relationship: "朋友", CreatedAt: now, UpdatedAt: now},
		{ID: "person-b", InstanceID: "littly", DisplayName: "小周", Relationship: "刚认识的人", Boundaries: "不喜欢深夜被打扰", CreatedAt: now, UpdatedAt: now},
	} {
		if err := store.PutPerson(context.Background(), person); err != nil {
			t.Fatal(err)
		}
	}
	provider := socialSituationProvider{social: store, clock: kernel.NewVirtualClock(now)}
	items, err := provider.Situation(context.Background(), brain.IncomingMessage{
		PersonID: "littly", Channel: "test", ConversationID: "group-1", ActorID: "person-a",
		ParticipantIDs: []string{"person-a", "person-b", "littly"},
	})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(items, "\n")
	if !strings.Contains(joined, "小周") || !strings.Contains(joined, "刚认识的人") || !strings.Contains(joined, "不喜欢深夜被打扰") {
		t.Fatalf("group participant situation missing: %+v", items)
	}
	if strings.Contains(joined, "littly 也在") {
		t.Fatalf("situation flattened littly into a participant: %+v", items)
	}
}

func TestSituationIncludesRegisteredPersonBeforeDreamAssessmentExists(t *testing.T) {
	store, err := social.OpenSQLiteStore(filepath.Join(t.TempDir(), "social.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Date(2026, 4, 4, 20, 0, 0, 0, time.UTC)
	if err := store.PutPerson(context.Background(), social.Person{ID: "owner", InstanceID: "littly", DisplayName: "Tori", Nickname: "Tori", Tier: social.TierIntimate, Relationship: "很亲近的人", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	provider := socialSituationProvider{social: store, clock: kernel.NewVirtualClock(now)}
	items, err := provider.Situation(context.Background(), brain.IncomingMessage{PersonID: "littly", Channel: "web", ConversationID: "local", ActorID: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(items, "\n")
	if !strings.Contains(joined, "Tori") || !strings.Contains(joined, "很亲近的人") {
		t.Fatalf("registered person invisible before dream assessment: %+v", items)
	}
}
