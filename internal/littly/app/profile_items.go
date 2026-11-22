package app

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/felinics/memoh/internal/littly/store"
)

// Profile items are the small, durable things she knows about someone: what they
// are called, what they like, what they cannot eat, when they are usually awake.
//
// They are separate from memories because they are read on every turn and must
// answer "what is true now", not "what happened". A memory records an event; a
// profile item records a standing fact with a source, a confidence and a way for
// the person to correct it.
//
// Three rules are enforced here, in code:
//   - a fact learned by her own guess never becomes a certain fact, and sensitive
//     attributes cannot be inferred at all;
//   - every item names its evidence;
//   - the person it is about can correct it, date it out, or say it was never
//     about them, and that answer is final until new evidence arrives.

// The profile types live in store, because they are fields of the runtime state.
type (
	ProfileSource     = store.ProfileSource
	ProfileConfidence = store.ProfileConfidence
	ProfileStatus     = store.ProfileStatus
	ProfileFeedback   = store.ProfileFeedback
	ProfileItem       = store.ProfileItem
)

const (
	ProfileFromUser     = store.ProfileFromUser
	ProfileFromExternal = store.ProfileFromExternal
	ProfileFromAgent    = store.ProfileFromAgent

	ProfileCertain  = store.ProfileCertain
	ProfileProbable = store.ProfileProbable
	ProfileGuess    = store.ProfileGuess

	ProfileActive     = store.ProfileActive
	ProfileSuperseded = store.ProfileSuperseded
	ProfileRejected   = store.ProfileRejected

	ProfileFeedbackCorrect   = store.ProfileFeedbackCorrect
	ProfileFeedbackOutOfDate = store.ProfileFeedbackOutOfDate
	ProfileFeedbackNotAboutMe = store.ProfileFeedbackNotAboutMe
)

// profileSingleValued attributes hold at most one active value; the rest are
// lists that grow.
var profileSingleValued = map[string]bool{
	"name": true, "nickname": true, "pronoun": true, "timezone": true,
	"cadence": true, "birthday": true,
}

// profileSensitive attributes describe the body, identity, health, money or
// private life. Her own inference may never create one.
var profileSensitive = map[string]bool{
	"health": true, "diagnosis": true, "medication": true, "allergy": true,
	"religion": true, "ethnicity": true, "sexuality": true, "politics": true,
	"income": true, "address": true, "identity_number": true, "body": true,
	"boundaries": true,
}

// ProfileItemInput is a request to record a standing fact.
type ProfileItemInput struct {
	PersonID    string
	Attribute   string
	Value       string
	Source      ProfileSource
	Confidence  ProfileConfidence
	EvidenceIDs []string
}

// ProfileReceipt reports what happened, including the active items.
type ProfileReceipt struct {
	Kind       ProfileResultKind `json:"result_kind"`
	ReasonCode string        `json:"reason_code"`
	Item       ProfileItem   `json:"item"`
	Items      []ProfileItem `json:"items,omitempty"`
}

// ProfileResultKind is what happened to a standing fact.
//
// It is its own type with its own vocabulary: reusing the memory-command result
// strings made "replaced" mean two different things depending on which receipt a
// caller was holding.
type ProfileResultKind string

const (
	// ProfileStored means the fact is now held.
	ProfileStored ProfileResultKind = "stored"
	// ProfileReplaced means a previous value was superseded.
	ProfileReplaced ProfileResultKind = "replaced"
	// ProfileUnchanged means the same fact arrived again; only evidence was
	// merged.
	ProfileUnchanged ProfileResultKind = "unchanged"
	// ProfileRefused means nothing was written.
	ProfileRefused ProfileResultKind = "refused"
)

// UpsertProfileItem records a standing fact.
//
// A new value for a single-valued attribute supersedes the old one instead of
// overwriting it, so "she used to call him 小李" survives the change.
func (s *Service) UpsertProfileItem(ctx context.Context, in ProfileItemInput) (ProfileReceipt, error) {
	in.PersonID = strings.TrimSpace(in.PersonID)
	in.Attribute = strings.ToLower(strings.TrimSpace(in.Attribute))
	in.Value = strings.TrimSpace(in.Value)
	if in.PersonID == "" || in.Attribute == "" || in.Value == "" {
		return ProfileReceipt{Kind: ProfileRefused, ReasonCode: ReasonInvalidScope}, nil
	}
	snapshot := s.st.Snapshot()
	if _, ok := snapshot.GetPerson(in.PersonID); !ok {
		return ProfileReceipt{Kind: ProfileRefused, ReasonCode: ReasonTargetMissing}, nil
	}
	if in.Source == "" {
		in.Source = ProfileFromUser
	}
	if in.Confidence == "" {
		in.Confidence = ProfileProbable
		if in.Source == ProfileFromUser {
			in.Confidence = ProfileCertain
		}
	}
	// A guess never becomes a fact, and a body/identity fact may not be guessed
	// at all: that is how an inference turns into a claim about a real person.
	if in.Source == ProfileFromAgent {
		if profileSensitive[in.Attribute] {
			return ProfileReceipt{Kind: ProfileRefused, ReasonCode: "sensitive_attribute"}, nil
		}
		if in.Confidence == ProfileCertain {
			in.Confidence = ProfileProbable
		}
	}
	if profileSensitive[in.Attribute] && len(in.EvidenceIDs) == 0 {
		return ProfileReceipt{Kind: ProfileRefused, ReasonCode: ReasonNoEvidence}, nil
	}

	now := s.Now()
	var stored ProfileItem
	result := ProfileStored
	err := s.st.Mutate(func(st *store.State) error {
		rows := st.ProfileItems
		single := profileSingleValued[in.Attribute]
		for i, row := range rows {
			if row.PersonID != in.PersonID || row.Attribute != in.Attribute || row.Status != ProfileActive {
				continue
			}
			if row.Value == in.Value {
				// Same fact again: keep the evidence, do not create a duplicate.
				row.EvidenceIDs = mergeStrings(row.EvidenceIDs, in.EvidenceIDs)
				row.UpdatedAt = now
				row.Revision++
				if row.Confidence != ProfileCertain && in.Confidence == ProfileCertain {
					row.Confidence = ProfileCertain
				}
				rows[i] = row
				stored, result = row, ProfileUnchanged
				st.ProfileItems = rows
				return nil
			}
			if single {
				row.Status = ProfileSuperseded
				row.UpdatedAt = now
				row.Revision++
				rows[i] = row
			}
		}
		item := ProfileItem{
			ID: store.NewID("pf"), PersonID: in.PersonID, Attribute: in.Attribute,
			Value: in.Value, Source: in.Source, Confidence: in.Confidence,
			Status: ProfileActive, EvidenceIDs: in.EvidenceIDs, Revision: 1,
			CreatedAt: now, UpdatedAt: now,
		}
		if single {
			item.Supersedes = lastActiveID(rows, in.PersonID, in.Attribute, item.ID)
			result = ProfileReplaced
		}
		rows = append(rows, item)
		stored = item
		st.ProfileItems = rows
		return nil
	})
	if err != nil {
		return ProfileReceipt{}, err
	}
	return ProfileReceipt{Kind: result, ReasonCode: ReasonOK, Item: stored, Items: s.ProfileItems(in.PersonID)}, nil
}

// lastActiveID finds the id the new value replaces, for a readable history.
func lastActiveID(rows []ProfileItem, personID, attribute, exclude string) string {
	for _, row := range rows {
		if row.PersonID == personID && row.Attribute == attribute && row.ID != exclude {
			return row.ID
		}
	}
	return ""
}

// SetProfileFeedback records what the person said about an item.
//
// The three answers mean different things and must not be collapsed:
//   - correct: the value holds (optionally with a corrected value);
//   - out_of_date: it used to be true, so it stops being used but stays as
//     history;
//   - not_about_me: it was never true, so it is rejected and excluded.
func (s *Service) SetProfileFeedback(ctx context.Context, itemID string, feedback ProfileFeedback, correctedValue string) (ProfileReceipt, error) {
	switch feedback {
	case ProfileFeedbackCorrect, ProfileFeedbackOutOfDate, ProfileFeedbackNotAboutMe:
	default:
		return ProfileReceipt{Kind: ProfileRefused, ReasonCode: "unknown_feedback"}, nil
	}
	itemID = strings.TrimSpace(itemID)
	if itemID == "" {
		return ProfileReceipt{Kind: ProfileRefused, ReasonCode: ReasonTargetMissing}, nil
	}
	now := s.Now()
	var stored ProfileItem
	var personID string
	err := s.st.Mutate(func(st *store.State) error {
		rows := st.ProfileItems
		found := false
		for i, row := range rows {
			if row.ID != itemID {
				continue
			}
			found = true
			personID = row.PersonID
			row.Feedback = feedback
			row.UpdatedAt = now
			row.Revision++
			switch feedback {
			case ProfileFeedbackCorrect:
				row.Confidence = ProfileCertain
				row.Status = ProfileActive
				if v := strings.TrimSpace(correctedValue); v != "" {
					row.Value = v
				}
			case ProfileFeedbackOutOfDate:
				row.Status = ProfileSuperseded
			case ProfileFeedbackNotAboutMe:
				row.Status = ProfileRejected
			}
			rows[i] = row
			stored = row
		}
		if !found {
			return fmt.Errorf("profile_item_missing")
		}
		st.ProfileItems = rows
		return nil
	})
	if err != nil {
		if strings.Contains(err.Error(), "profile_item_missing") {
			return ProfileReceipt{Kind: ProfileRefused, ReasonCode: ReasonTargetMissing}, nil
		}
		return ProfileReceipt{}, err
	}
	// A correction keeps the fact in use; the other two answers take it out.
	kind := ProfileReplaced
	if feedback == ProfileFeedbackCorrect {
		kind = ProfileStored
	}
	return ProfileReceipt{Kind: kind, ReasonCode: ReasonOK, Item: stored, Items: s.ProfileItems(personID)}, nil
}


// ProfileItems lists the items she holds about one person: active first, then
// the history that explains them.
func (s *Service) ProfileItems(personID string) []ProfileItem {
	snapshot := s.st.Snapshot()
	out := make([]ProfileItem, 0, len(snapshot.ProfileItems))
	for _, item := range snapshot.ProfileItems {
		if item.PersonID == personID {
			out = append(out, item)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].Status == ProfileActive) != (out[j].Status == ProfileActive) {
			return out[i].Status == ProfileActive
		}
		if out[i].Attribute != out[j].Attribute {
			return out[i].Attribute < out[j].Attribute
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out
}

// ActiveProfileItems is what a prompt may use: only what is true now, and never
// what the person rejected.
func (s *Service) ActiveProfileItems(personID string) []ProfileItem {
	out := []ProfileItem{}
	for _, item := range s.ProfileItems(personID) {
		if item.Status == ProfileActive {
			out = append(out, item)
		}
	}
	return out
}
