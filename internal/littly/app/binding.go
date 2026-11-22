package app

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

var ErrBindingInvalid = errors.New("binding code invalid, expired or already consumed")

// ConsumeBinding handles explicit identity claims before they reach the model.
// Only a valid single-use token issued by the authenticated console can claim
// the owner; display names and ordinary chat content never imply ownership.
func (s *Service) ConsumeBinding(ctx context.Context, channel, externalID, text string) (bool, error) {
	fields := strings.Fields(strings.TrimSpace(text))
	if len(fields) == 0 || (fields[0] != "绑定" && strings.ToLower(fields[0]) != "bind") {
		return false, nil
	}
	if len(fields) != 2 || strings.TrimSpace(channel) == "" || strings.TrimSpace(externalID) == "" {
		return true, ErrBindingInvalid
	}
	if err := ctx.Err(); err != nil {
		return true, err
	}
	err := s.st.Mutate(func(st *store.State) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		raw, err := json.Marshal(st.Meta["console.bind_tokens"])
		if err != nil {
			return err
		}
		var tokens []struct {
			Channel   string     `json:"channel"`
			CodeHash  string     `json:"codeHash"`
			Target    string     `json:"target"`
			ExpiresAt time.Time  `json:"expiresAt"`
			UsedAt    *time.Time `json:"usedAt"`
		}
		if json.Unmarshal(raw, &tokens) != nil {
			return ErrBindingInvalid
		}
		now := nowUTC()
		digest := sha256.Sum256([]byte(strings.ToUpper(strings.TrimSpace(fields[1]))))
		hash := hex.EncodeToString(digest[:])
		for i, token := range tokens {
			if token.Channel != channel || token.Target != "owner" || subtle.ConstantTimeCompare([]byte(token.CodeHash), []byte(hash)) != 1 {
				continue
			}
			if token.UsedAt != nil || !token.ExpiresAt.After(now) {
				return ErrBindingInvalid
			}
			identities := map[string]string{}
			b, _ := json.Marshal(st.Meta["console.owner_identities"])
			_ = json.Unmarshal(b, &identities)
			if identities == nil {
				identities = map[string]string{}
			}
			identities[channel] = externalID
			st.Meta["console.owner_identities"] = identities
			tokens[i].UsedAt = &now
			st.Meta["console.bind_tokens"] = tokens
			return nil
		}
		return ErrBindingInvalid
	})
	return true, err
}

func ownerIdentities(st *store.State) map[string]string {
	identities := map[string]string{}
	b, _ := json.Marshal(st.Meta["console.owner_identities"])
	_ = json.Unmarshal(b, &identities)
	if identities == nil {
		identities = map[string]string{}
	}
	if id, ok := st.Meta["wechat_owner_external_id"].(string); ok && id != "" {
		identities["wechat"] = id
	}
	return identities
}
func (s *Service) ResolveChannelPerson(channel, externalID, name string) (store.Person, error) {
	var owner bool
	_ = s.st.View(func(st *store.State) error {
		owner = externalID != "" && ownerIdentities(st)[channel] == externalID
		return nil
	})
	if owner {
		return s.Person(), nil
	}
	return s.EnsureContact(channel, externalID, name)
}

// OwnerNotificationChannels enumerates enabled, explicitly claimed delivery
// identities. It does not infer a destination from a name or another channel.
func (s *Service) OwnerNotificationChannels() []string {
	cfg := s.Config()
	st := s.st.Snapshot()
	identities := ownerIdentities(&st)
	out := []string{"web"}
	if cfg.Channels.SnowLuma.Enabled && (cfg.Channels.SnowLuma.OwnerExternalID != "" || identities["snowluma"] != "") {
		out = append(out, "snowluma")
	}
	for _, typ := range supportedChannelTypes {
		if cfg.Channels.Connections[typ].Enabled && identities[typ] != "" {
			out = append(out, typ)
		}
	}
	return out
}
