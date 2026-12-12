// Package social owns continuous people and their channel-account bindings.
// A channel identity is evidence about where a person can be reached; it is
// never the person themselves.
package social

import (
	"fmt"
	"strings"
	"time"
)

const (
	TierStranger     = "stranger"
	TierAcquaintance = "acquaintance"
	TierFriend       = "friend"
	TierIntimate     = "intimate"
	TierBlocked      = "blocked"
	TierArchived     = "archived"
)

type Person struct {
	ID           string
	InstanceID   string
	DisplayName  string
	Nickname     string
	Timezone     string
	Tier         string
	Relationship string
	Important    bool
	Brief        string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func ValidatePerson(person Person) error {
	if strings.TrimSpace(person.ID) == "" || strings.TrimSpace(person.InstanceID) == "" {
		return fmt.Errorf("person id and instance id are required")
	}
	if strings.TrimSpace(person.DisplayName) == "" {
		return fmt.Errorf("person %q display name is required", person.ID)
	}
	if person.Tier == "" {
		person.Tier = TierStranger
	}
	switch person.Tier {
	case TierStranger, TierAcquaintance, TierFriend, TierIntimate, TierBlocked, TierArchived:
	default:
		return fmt.Errorf("person %q tier %q is invalid", person.ID, person.Tier)
	}
	if person.CreatedAt.IsZero() || person.UpdatedAt.IsZero() {
		return fmt.Errorf("person %q timestamps are required", person.ID)
	}
	return nil
}

type ChannelAccount struct {
	ID             string
	InstanceID     string
	PersonID       string
	Channel        string
	ExternalID     string
	ConversationID string
	Verified       bool
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func ValidateChannelAccount(account ChannelAccount) error {
	if strings.TrimSpace(account.ID) == "" || strings.TrimSpace(account.InstanceID) == "" || strings.TrimSpace(account.PersonID) == "" {
		return fmt.Errorf("channel account id, instance id and person id are required")
	}
	if strings.TrimSpace(account.Channel) == "" || strings.TrimSpace(account.ExternalID) == "" {
		return fmt.Errorf("channel account %q channel and external id are required", account.ID)
	}
	if account.CreatedAt.IsZero() || account.UpdatedAt.IsZero() {
		return fmt.Errorf("channel account %q timestamps are required", account.ID)
	}
	return nil
}
