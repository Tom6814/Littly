package server

import (
	"context"
	"fmt"
	"time"

	"github.com/felinics/memoh/internal/littly/brain"
	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/social"
)

type socialSituationProvider struct {
	social social.Store
	clock  kernel.Clock
}

func (p socialSituationProvider) Situation(ctx context.Context, input brain.IncomingMessage) ([]string, error) {
	if p.social == nil || p.clock == nil {
		return nil, nil
	}
	presence, err := p.social.PresenceForConversation(ctx, firstNonEmptyString(input.PersonID, "littly"), input.Channel, input.ConversationID)
	if err != nil {
		return nil, err
	}
	out := []string{}
	now := p.clock.Now()
	for _, item := range presence {
		if item.State == social.PresenceOffline || now.Sub(item.UpdatedAt) > 15*time.Minute {
			continue
		}
		name := item.PersonID
		if person, found, err := p.social.Person(ctx, item.InstanceID, item.PersonID); err == nil && found && person.DisplayName != "" {
			name = person.DisplayName
		}
		switch item.State {
		case social.PresenceTyping:
			out = append(out, fmt.Sprintf("%s 此刻正在输入。", name))
		case social.PresenceOnline:
			out = append(out, fmt.Sprintf("%s 此刻在这里。", name))
		case social.PresenceAway:
			out = append(out, fmt.Sprintf("%s 刚刚离开了一会儿。", name))
		}
	}
	return out, nil
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
