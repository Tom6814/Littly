package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

func bindingHash(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}
func TestBindingClaimsOneOwnerAcrossChannelsAndRejectsReuse(t *testing.T) {
	s := newTestService(t)
	err := s.st.Mutate(func(st *store.State) error {
		st.Meta["console.bind_tokens"] = []map[string]any{
			{"channel": "telegram", "codeHash": bindingHash("AABB"), "target": "owner", "expiresAt": time.Now().Add(time.Minute)},
			{"channel": "snowluma", "codeHash": bindingHash("CCDD"), "target": "owner", "expiresAt": time.Now().Add(time.Minute)},
			{"channel": "discord", "codeHash": bindingHash("EXPIRED"), "target": "owner", "expiresAt": time.Now().Add(-time.Minute)},
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, claim := range []struct{ channel, ext, text string }{{"telegram", "tg-owner", "绑定 aabb"}, {"snowluma", "qq-owner", "bind CCDD"}} {
		handled, err := s.ConsumeBinding(context.Background(), claim.channel, claim.ext, claim.text)
		if !handled || err != nil {
			t.Fatalf("claim: %v %v", handled, err)
		}
		p, err := s.ResolveChannelPerson(claim.channel, claim.ext, "name")
		if err != nil || p.ID != "owner" {
			t.Fatalf("owner identity lost: %+v %v", p, err)
		}
	}
	for _, claim := range []struct{ channel, ext, text string }{{"telegram", "attacker", "绑定 AABB"}, {"discord", "attacker", "绑定 EXPIRED"}, {"telegram", "attacker", "绑定 wrong"}, {"slack", "attacker", "绑定 CCDD"}} {
		handled, err := s.ConsumeBinding(context.Background(), claim.channel, claim.ext, claim.text)
		if !handled || err == nil {
			t.Fatal("invalid claim accepted")
		}
		p, err := s.ResolveChannelPerson(claim.channel, claim.ext, "owner")
		if err != nil || p.ID == "owner" {
			t.Fatal("display name elevated identity")
		}
	}
	if handled, _ := s.ConsumeBinding(context.Background(), "telegram", "friend", "hello"); handled {
		t.Fatal("ordinary text treated as claim")
	}
}
func TestOwnerNotificationChannelsRequireEnabledExplicitIdentity(t *testing.T) {
	s := newTestService(t)
	s.mu.Lock()
	cfg := s.cfg
	cfg.Channels.SnowLuma.Enabled = true
	cfg.Channels.SnowLuma.OwnerExternalID = "qq-owner"
	for _, typ := range []string{"wechat", "telegram", "discord"} {
		v := cfg.Channels.Connections[typ]
		v.Enabled = true
		cfg.Channels.Connections[typ] = v
	}
	s.cfg = cfg
	s.mu.Unlock()
	if err := s.st.Mutate(func(st *store.State) error {
		st.Meta["wechat_owner_external_id"] = "scanner"
		st.Meta["console.owner_identities"] = map[string]string{"telegram": "tg-owner"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got := s.OwnerNotificationChannels()
	have := map[string]bool{}
	for _, typ := range got {
		have[typ] = true
	}
	if !have["web"] || !have["snowluma"] || !have["wechat"] || !have["telegram"] || have["discord"] {
		t.Fatalf("invalid subscriptions: %v", got)
	}
}
