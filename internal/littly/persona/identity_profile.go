package persona

import (
	"fmt"
	"strings"
	"time"
)

// IdentityProfile holds structured stable facts about the person instance.
// It is neither the initial Identity Seed conception nor evolving SELF:
// updating one must not overwrite the others. BirthDate is a civil calendar
// date, never a timestamp and never a persisted age.
type IdentityProfile struct {
	InstanceID string    `json:"instance_id,omitempty"`
	Name       string    `json:"name"`
	Nickname   string    `json:"nickname,omitempty"`
	BirthDate  string    `json:"birth_date,omitempty"`
	CreatedAt  time.Time `json:"created_at,omitempty"`
	UpdatedAt  time.Time `json:"updated_at,omitempty"`
}

func NormalizeIdentityProfile(profile IdentityProfile, instanceID string, now time.Time) IdentityProfile {
	profile.InstanceID = strings.TrimSpace(profile.InstanceID)
	if profile.InstanceID == "" {
		profile.InstanceID = strings.TrimSpace(instanceID)
	}
	profile.Name = strings.TrimSpace(profile.Name)
	if profile.Name == "" {
		profile.Name = "Littly"
	}
	profile.Nickname = strings.TrimSpace(profile.Nickname)
	profile.BirthDate = strings.TrimSpace(profile.BirthDate)
	if profile.CreatedAt.IsZero() {
		profile.CreatedAt = now
	}
	profile.UpdatedAt = now
	return profile
}

func ValidateIdentityProfile(profile IdentityProfile) error {
	if strings.TrimSpace(profile.InstanceID) == "" {
		return fmt.Errorf("identity profile instance id is required")
	}
	if strings.TrimSpace(profile.Name) == "" {
		return fmt.Errorf("identity profile name is required")
	}
	if len([]rune(profile.Name)) > 80 || len([]rune(profile.Nickname)) > 80 {
		return fmt.Errorf("identity profile name or nickname is too long")
	}
	if profile.BirthDate != "" {
		parsed, err := time.Parse("2006-01-02", profile.BirthDate)
		if err != nil || parsed.Format("2006-01-02") != profile.BirthDate {
			return fmt.Errorf("birth_date must be a complete calendar date in YYYY-MM-DD form")
		}
	}
	return nil
}

func DefaultIdentityProfile(instanceID string, now time.Time) IdentityProfile {
	return NormalizeIdentityProfile(IdentityProfile{Name: "Littly"}, instanceID, now)
}
