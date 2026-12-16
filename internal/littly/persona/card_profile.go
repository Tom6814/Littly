package persona

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// CardContactMethod is one public way to reach her. Visibility is part of the
// data, not a UI-only filter: hidden methods never leave the owner API.
type CardContactMethod struct {
	ID      string `json:"id"`
	Channel string `json:"channel"`
	Label   string `json:"label,omitempty"`
	Account string `json:"account,omitempty"`
	QRText  string `json:"qr_text,omitempty"`
	Visible bool   `json:"visible"`
}

// CardProfile is the editable public-card material. Avatar bytes live in the
// instance data directory; the profile stores only the content type and the
// contact methods.
type CardProfile struct {
	InstanceID        string              `json:"instance_id,omitempty"`
	AvatarContentType string              `json:"avatar_content_type,omitempty"`
	Contacts          []CardContactMethod `json:"contacts"`
	CreatedAt         time.Time           `json:"created_at,omitempty"`
	UpdatedAt         time.Time           `json:"updated_at,omitempty"`
}

var cardChannelPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

func NormalizeCardProfile(profile CardProfile, instanceID string, now time.Time) CardProfile {
	profile.InstanceID = strings.TrimSpace(profile.InstanceID)
	if profile.InstanceID == "" {
		profile.InstanceID = strings.TrimSpace(instanceID)
	}
	profile.AvatarContentType = strings.TrimSpace(profile.AvatarContentType)
	if profile.Contacts == nil {
		profile.Contacts = []CardContactMethod{}
	}
	contacts := make([]CardContactMethod, 0, len(profile.Contacts))
	for i, contact := range profile.Contacts {
		contact.Channel = strings.ToLower(strings.TrimSpace(contact.Channel))
		contact.Label = strings.TrimSpace(contact.Label)
		contact.Account = strings.TrimSpace(contact.Account)
		contact.QRText = strings.TrimSpace(contact.QRText)
		contact.ID = strings.TrimSpace(contact.ID)
		if contact.ID == "" {
			contact.ID = fmt.Sprintf("%s-%d", contact.Channel, i+1)
		}
		contacts = append(contacts, contact)
	}
	profile.Contacts = contacts
	if profile.CreatedAt.IsZero() {
		profile.CreatedAt = now
	}
	profile.UpdatedAt = now
	return profile
}

func ValidateCardProfile(profile CardProfile) error {
	if strings.TrimSpace(profile.InstanceID) == "" {
		return fmt.Errorf("card profile instance id is required")
	}
	if profile.AvatarContentType != "" && profile.AvatarContentType != "image/png" && profile.AvatarContentType != "image/jpeg" && profile.AvatarContentType != "image/webp" {
		return fmt.Errorf("avatar must be png, jpeg or webp")
	}
	if len(profile.Contacts) > 30 {
		return fmt.Errorf("card contacts are limited to 30")
	}
	seen := map[string]bool{}
	for _, contact := range profile.Contacts {
		if !cardChannelPattern.MatchString(contact.Channel) {
			return fmt.Errorf("contact channel must be a lowercase channel name")
		}
		if contact.Account == "" && contact.QRText == "" {
			return fmt.Errorf("contact %q needs an account or qr_text", contact.Channel)
		}
		if len([]rune(contact.Label)) > 60 || len([]rune(contact.Account)) > 160 || len([]rune(contact.QRText)) > 2000 || len([]rune(contact.ID)) > 80 {
			return fmt.Errorf("card contact field is too long")
		}
		if seen[contact.ID] {
			return fmt.Errorf("duplicate card contact id %q", contact.ID)
		}
		seen[contact.ID] = true
	}
	return nil
}

func DefaultCardProfile(instanceID string, now time.Time) CardProfile {
	return NormalizeCardProfile(CardProfile{Contacts: []CardContactMethod{}}, instanceID, now)
}
