package server

import (
	"context"
	"fmt"
	"time"

	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/social"
)

type socialSituationProvider struct {
	social social.Store
	clock  kernel.Clock
}

func (p socialSituationProvider) Situation(ctx context.Context, input brain.IncomingMessage) ([]string, error) {
	if p.social == nil || p.clock == nil {
		return nil, nil
	}
	out := []string{}
	if place := brain.ChannelSocialContext(input.Channel, input.ConversationType); place != "" {
		out = append(out, place)
	}
	if input.ActorID != "" && input.ActorID != "littly" {
		if person, found, err := p.social.Person(ctx, firstNonEmptyString(input.PersonID, "littly"), input.ActorID); err != nil {
			return nil, err
		} else if found {
			if items, err := p.social.RelationshipAssessments(ctx, person.InstanceID, person.ID, 1); err != nil {
				return nil, err
			} else if len(items) > 0 {
				latest := items[0]
				switch latest.Certainty {
				case social.RelationshipSpeculative:
					line := fmt.Sprintf("你对 %s 的关系理解还只是猜测：%s。", person.DisplayName, latest.Summary)
					if latest.ConfirmationQuestion != "" {
						line += " 你心里还留着想确认的问题。"
					}
					out = append(out, line)
				case social.RelationshipContested:
					out = append(out, fmt.Sprintf("你对 %s 的关系判断有冲突证据：%s。", person.DisplayName, latest.Summary))
				default:
					out = append(out, fmt.Sprintf("在你的理解里，%s 是%s：%s。", person.DisplayName, person.Relationship, latest.Summary))
				}
			} else if person.Relationship != "" {
				label := person.DisplayName
				if person.Nickname != "" {
					label = person.Nickname
				}
				// Registered social identity is immediate knowledge, not something that
				// must wait for nightly Dream. Without this floor she can meet a
				// verified owner or close person and still act as if they were nobody.
				out = append(out, fmt.Sprintf("正在和你说话的是 %s；你目前把ta理解为%s。", label, person.Relationship))
			} else if person.Tier != "" && person.Tier != social.TierStranger {
				out = append(out, fmt.Sprintf("正在和你说话的是 %s；这个人对你来说不是完全陌生的人。", person.DisplayName))
			}
			if person.Timezone != "" {
				out = append(out, fmt.Sprintf("%s 的明确时区是 %s；涉及ta说出的自然语言时间时，系统会把这个作为人的时区线索，而不是猜测。", person.DisplayName, person.Timezone))
			}
			if person.Boundaries != "" {
				out = append(out, fmt.Sprintf("你记得与 %s 相处时需要注意：%s。", person.DisplayName, person.Boundaries))
			}
		}
	}
	seenPeople := map[string]bool{input.ActorID: true, "littly": true}
	for _, participantID := range input.ParticipantIDs {
		if participantID == "" || seenPeople[participantID] {
			continue
		}
		seenPeople[participantID] = true
		person, found, err := p.social.Person(ctx, firstNonEmptyString(input.PersonID, "littly"), participantID)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		label := person.DisplayName
		if label == "" {
			label = person.ID
		}
		if person.Relationship != "" {
			out = append(out, fmt.Sprintf("%s 也在这个社会场域里；你目前把ta理解为%s。", label, person.Relationship))
		} else {
			out = append(out, fmt.Sprintf("%s 也在这个社会场域里。", label))
		}
		if person.Boundaries != "" {
			out = append(out, fmt.Sprintf("你记得与 %s 相处时需要注意：%s。", label, person.Boundaries))
		}
		if len(seenPeople) >= 6 {
			break
		}
	}
	presence, err := p.social.PresenceForConversation(ctx, firstNonEmptyString(input.PersonID, "littly"), input.Channel, input.ConversationID)
	if err != nil {
		return nil, err
	}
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
