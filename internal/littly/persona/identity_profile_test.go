package persona

import (
	"context"
	"testing"
	"time"
)

func TestIdentityProfileValidationRejectsIncompleteOrImpossibleBirthday(t *testing.T) {
	valid := NormalizeIdentityProfile(IdentityProfile{Name: "小璃", Nickname: "璃璃", BirthDate: "2001-02-03"}, "littly", time.Now().UTC())
	if err := ValidateIdentityProfile(valid); err != nil {
		t.Fatalf("valid profile rejected: %v", err)
	}
	for _, bad := range []string{"2001-02", "02-03", "2001/02/03", "2001-02-30", "2001-02-03T00:00:00Z"} {
		profile := valid
		profile.BirthDate = bad
		if err := ValidateIdentityProfile(profile); err == nil {
			t.Fatalf("incomplete/impossible birthday %q accepted", bad)
		}
	}
}

func TestSQLiteIdentityProfileRoundTripPreservesCreatedAtAndUpdatesFacts(t *testing.T) {
	ctx := context.Background()
	store := openPersonaStore(t)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	profile := NormalizeIdentityProfile(IdentityProfile{Name: "小璃", Nickname: "璃璃", BirthDate: "2001-02-03"}, "littly", now)
	if err := store.PutIdentityProfile(ctx, profile); err != nil {
		t.Fatalf("put profile: %v", err)
	}
	loaded, found, err := store.IdentityProfile(ctx, "littly")
	if err != nil || !found || loaded.Name != "小璃" || loaded.Nickname != "璃璃" || loaded.BirthDate != "2001-02-03" {
		t.Fatalf("profile roundtrip wrong: %+v found=%v err=%v", loaded, found, err)
	}
	created := loaded.CreatedAt
	updated := NormalizeIdentityProfile(IdentityProfile{Name: "Littly", Nickname: "小璃", BirthDate: ""}, "littly", now.Add(time.Hour))
	updated.CreatedAt = created
	if err := store.PutIdentityProfile(ctx, updated); err != nil {
		t.Fatalf("update profile: %v", err)
	}
	loaded, found, err = store.IdentityProfile(ctx, "littly")
	if err != nil || !found || loaded.Name != "Littly" || loaded.Nickname != "小璃" || loaded.BirthDate != "" {
		t.Fatalf("updated profile wrong: %+v found=%v err=%v", loaded, found, err)
	}
	if !loaded.CreatedAt.Equal(created) || !loaded.UpdatedAt.After(created) {
		t.Fatalf("profile timestamps wrong: %+v", loaded)
	}
}
