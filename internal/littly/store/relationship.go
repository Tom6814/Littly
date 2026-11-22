package store

import "time"

// Two standing structures live in the runtime state as real fields rather than as
// maps inside Meta.
//
// They were originally kept in Meta as []any of map[string]any, which forced a
// hand-written encoder and decoder and produced two separate classes of bug: a
// value written inside a mutation is still a Go type ([]string, time.Time) while
// the same value after a reload is a JSON type ([]any, string). Typing them here
// removes that whole class instead of patching each occurrence.

// FocusCategory is the kind of relationship position a person holds.
type FocusCategory string

const (
	// FocusPrimary is the single fixed position, bound to the existing
	// favourite person. It cannot be claimed by the agent flow.
	FocusPrimary FocusCategory = "primary"
	// FocusPriority is one of the adjustable positions.
	FocusPriority FocusCategory = "priority"
)

// FocusState is the standing of a position.
type FocusState string

const (
	FocusActive  FocusState = "active"
	FocusCooling FocusState = "cooling"
	FocusDormant FocusState = "dormant"
)

// RelationshipFocus is one filled position.
//
// A position is a maintenance-priority decision. It is not a claim about who
// matters most and it is never announced to a contact.
type RelationshipFocus struct {
	AgentID     string        `json:"agent_id"`
	PersonID    string        `json:"person_id"`
	Category    FocusCategory `json:"category"`
	State       FocusState    `json:"state"`
	Origin      string        `json:"selection_origin"` // manual|agent
	Locked      bool          `json:"locked"`
	Revision    int           `json:"revision"`
	SelectedAt  time.Time     `json:"selected_at"`
	ReviewedAt  time.Time     `json:"reviewed_at"`
	ChangedAt   time.Time     `json:"last_changed_at"`
	Rationale   string        `json:"rationale,omitempty"`
	EvidenceIDs []string      `json:"rationale_evidence_ids,omitempty"`
}

// ProfileSource is where a standing fact came from.
type ProfileSource string

const (
	// ProfileFromUser is something they said about themselves.
	ProfileFromUser ProfileSource = "user_profile"
	// ProfileFromExternal is a linked account or a page they own.
	ProfileFromExternal ProfileSource = "sourced_external"
	// ProfileFromAgent is her own inference.
	ProfileFromAgent ProfileSource = "agent_inference"
)

// ProfileConfidence qualifies how strongly a fact is held.
type ProfileConfidence string

const (
	ProfileCertain  ProfileConfidence = "certain"
	ProfileProbable ProfileConfidence = "probable"
	ProfileGuess    ProfileConfidence = "guess"
)

// ProfileStatus is the lifecycle of a standing fact.
type ProfileStatus string

const (
	ProfileActive     ProfileStatus = "active"
	ProfileSuperseded ProfileStatus = "superseded"
	ProfileRejected   ProfileStatus = "rejected"
)

// ProfileFeedback is what the person said about an item.
type ProfileFeedback string

const (
	// ProfileFeedbackCorrect means the value was right or has been fixed.
	ProfileFeedbackCorrect ProfileFeedback = "correct"
	// ProfileFeedbackOutOfDate means it used to be true.
	ProfileFeedbackOutOfDate ProfileFeedback = "out_of_date"
	// ProfileFeedbackNotAboutMe means it was never about them.
	ProfileFeedbackNotAboutMe ProfileFeedback = "not_about_me"
)

// ProfileItem is one standing fact about a person: what they are called, what
// they like, what they cannot eat. It is read on every turn, so it answers "what
// is true now" rather than "what happened".
type ProfileItem struct {
	ID          string            `json:"id"`
	PersonID    string            `json:"person_id"`
	Attribute   string            `json:"attribute"`
	Value       string            `json:"value"`
	Source      ProfileSource     `json:"source"`
	Confidence  ProfileConfidence `json:"confidence"`
	Status      ProfileStatus     `json:"status"`
	EvidenceIDs []string          `json:"evidence_ids,omitempty"`
	Revision    int               `json:"revision"`
	Supersedes  string            `json:"supersedes,omitempty"`
	Feedback    ProfileFeedback   `json:"feedback,omitempty"`
	CreatedAt   time.Time         `json:"created_at"`
	UpdatedAt   time.Time         `json:"updated_at"`
}

// Focus returns the position held by a person, if any. An invalid position never
// matches.
func (s State) Focus(personID string) (RelationshipFocus, bool) {
	for _, f := range s.RelationshipFocus {
		if f.PersonID == personID && f.Category == FocusPriority && f.State != FocusDormant {
			return f, true
		}
	}
	return RelationshipFocus{}, false
}

// ProfileItemsFor returns every item held about one person, active first.
func (s State) ProfileItemsFor(personID string) []ProfileItem {
	out := make([]ProfileItem, 0, 4)
	for _, item := range s.ProfileItems {
		if item.PersonID == personID {
			out = append(out, item)
		}
	}
	return out
}

// HeartTrace is something she wrote down about one particular person: a moment,
// a thing she noticed, what she felt and did not say.
//
// It is scoped to that pair. It is not a whisper (which is hers alone), and
// reading it as the operator must not make it part of anybody's conversation:
// the prompt only ever loads the traces for the person in front of her, so an
// admin viewing them cannot widen that.
type HeartTrace struct {
	ID          string    `json:"id"`
	PersonID    string    `json:"person_id"`
	Body        string    `json:"body"`
	EvidenceIDs []string  `json:"evidence_ids,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// InsightCard is a conclusion she drew and saved without telling anybody.
//
// Saving is silent by construction: the service that creates a card has no way
// to send a message. Sharing is a separate, explicit act.
type InsightCard struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	PeopleIDs []string  `json:"people_ids,omitempty"`
	// EvidenceIDs are the archive events the conclusion rests on. A summary or
	// a restatement is not independent evidence.
	EvidenceIDs []string `json:"evidence_ids,omitempty"`
	// Status is saved|shared|dismissed.
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	SharedAt   *time.Time `json:"shared_at,omitempty"`
}
