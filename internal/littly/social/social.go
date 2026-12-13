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
	RelationshipConfirmed   = "confirmed"
	RelationshipSpeculative = "speculative"
	RelationshipContested   = "contested"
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
	ID          string `json:"id"`
	InstanceID  string `json:"instance_id"`
	DisplayName string `json:"display_name"`
	Nickname    string `json:"nickname"`
	// Timezone is only meaningful when explicitly configured for this person.
	// v3 never infers it from IP, language, host location or model guesses.
	Timezone     string `json:"timezone"`
	Tier         string `json:"tier"`
	Relationship string `json:"relationship"`
	// Boundaries are her evidence-shaped understanding of what this person has
	// asked for or objected to. They inform refusal/care; they are not an owner
	// permission rule and they may be revised by later evidence.
	Boundaries string    `json:"boundaries,omitempty"`
	Important  bool      `json:"important"`
	Brief      string    `json:"brief"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func ValidatePerson(person Person) error {
	if strings.TrimSpace(person.ID) == "" || strings.TrimSpace(person.InstanceID) == "" {
		return fmt.Errorf("person id and instance id are required")
	}
	if strings.TrimSpace(person.DisplayName) == "" {
		return fmt.Errorf("person %q display name is required", person.ID)
	}
	if strings.TrimSpace(person.Timezone) != "" {
		if _, err := time.LoadLocation(strings.TrimSpace(person.Timezone)); err != nil {
			return fmt.Errorf("person %q timezone %q is not a valid IANA timezone", person.ID, person.Timezone)
		}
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

const (
	PresenceOnline  = "online"
	PresenceTyping  = "typing"
	PresenceAway    = "away"
	PresenceOffline = "offline"
)

// Presence is edge-observed situation evidence. It is never a memory fact by
// itself; it only helps describe who is currently here.
type Presence struct {
	InstanceID     string    `json:"instance_id"`
	PersonID       string    `json:"person_id"`
	Channel        string    `json:"channel"`
	ConversationID string    `json:"conversation_id"`
	State          string    `json:"state"`
	LastActiveAt   time.Time `json:"last_active_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func ValidatePresence(presence Presence) error {
	if strings.TrimSpace(presence.InstanceID) == "" || strings.TrimSpace(presence.PersonID) == "" {
		return fmt.Errorf("presence instance id and person id are required")
	}
	if strings.TrimSpace(presence.Channel) == "" || strings.TrimSpace(presence.ConversationID) == "" {
		return fmt.Errorf("presence channel and conversation id are required")
	}
	switch presence.State {
	case PresenceOnline, PresenceTyping, PresenceAway, PresenceOffline:
	default:
		return fmt.Errorf("presence state %q is invalid", presence.State)
	}
	if presence.UpdatedAt.IsZero() {
		return fmt.Errorf("presence updated time is required")
	}
	return nil
}

type ChannelAccount struct {
	ID             string    `json:"id"`
	InstanceID     string    `json:"instance_id"`
	PersonID       string    `json:"person_id"`
	Channel        string    `json:"channel"`
	ExternalID     string    `json:"external_id"`
	ConversationID string    `json:"conversation_id"`
	Verified       bool      `json:"verified"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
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

// RelationshipAssessment is one evidence-backed revision of how she understands
// a person. The current Person row is only a projection; this append-only
// assessment is why she believes the relationship is what it is.
type RelationshipAssessment struct {
	ID             string   `json:"id"`
	InstanceID     string   `json:"instance_id"`
	PersonID       string   `json:"person_id"`
	Tier           string   `json:"tier,omitempty"`
	Relationship   string   `json:"relationship,omitempty"`
	Boundaries     string   `json:"boundaries,omitempty"`
	Brief          string   `json:"brief,omitempty"`
	Summary        string   `json:"summary"`
	SourceEventIDs []string `json:"source_event_ids"`
	// Certainty makes dashed inference explicit without turning it into a
	// permission state. Speculative ties may be real in her mind while remaining
	// honestly unconfirmed; contested means evidence points in multiple directions.
	Certainty            string    `json:"certainty"`
	NeedsConfirmation    bool      `json:"needs_confirmation,omitempty"`
	ConfirmationQuestion string    `json:"confirmation_question,omitempty"`
	SupersedesID         string    `json:"supersedes_id,omitempty"`
	CreatedBy            string    `json:"created_by"`
	CreatedAt            time.Time `json:"created_at"`
}

func ValidateRelationshipAssessment(assessment RelationshipAssessment) error {
	if strings.TrimSpace(assessment.ID) == "" || strings.TrimSpace(assessment.InstanceID) == "" || strings.TrimSpace(assessment.PersonID) == "" {
		return fmt.Errorf("relationship assessment id, instance id and person id are required")
	}
	if strings.TrimSpace(assessment.Summary) == "" {
		return fmt.Errorf("relationship assessment %q summary is required", assessment.ID)
	}
	if len(assessment.SourceEventIDs) == 0 {
		return fmt.Errorf("relationship assessment %q must cite source evidence", assessment.ID)
	}
	switch assessment.Certainty {
	case RelationshipConfirmed, RelationshipSpeculative, RelationshipContested:
	default:
		return fmt.Errorf("relationship assessment %q certainty %q is invalid", assessment.ID, assessment.Certainty)
	}
	if assessment.Tier != "" {
		switch assessment.Tier {
		case TierStranger, TierAcquaintance, TierFriend, TierIntimate, TierBlocked, TierArchived:
		default:
			return fmt.Errorf("relationship assessment %q tier %q is invalid", assessment.ID, assessment.Tier)
		}
	}
	if assessment.CreatedAt.IsZero() {
		return fmt.Errorf("relationship assessment %q created time is required", assessment.ID)
	}
	return nil
}
