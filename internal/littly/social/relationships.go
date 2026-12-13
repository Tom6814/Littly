package social

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/store"
)

type RelationshipInput struct {
	InstanceID           string
	PersonID             string
	Tier                 string
	Relationship         string
	Boundaries           string
	Brief                string
	Summary              string
	SourceEventIDs       []string
	Certainty            string
	NeedsConfirmation    bool
	ConfirmationQuestion string
	SupersedesID         string
	CreatedBy            string
}

// RelationshipService maintains her evidence graph of people. The graph may
// contain dashed speculative ties, but every tie must explain where it came
// from; certainty is epistemic state, not a permission level.
type RelationshipService struct {
	social      Store
	events      store.EventStore
	clock       kernel.Clock
	confirmGoal func(context.Context, RelationshipAssessment) error
}

func NewRelationshipService(socialStore Store, events store.EventStore, clock kernel.Clock) *RelationshipService {
	if socialStore == nil || events == nil || clock == nil {
		panic("social: relationship service requires social store, events and clock")
	}
	return &RelationshipService{social: socialStore, events: events, clock: clock}
}

// SetConfirmationGoalHandler lets the runtime express uncertainty as her own
// wish to ask somebody. The service does not require confirmation; it merely
// preserves the question as a possible social intention.
func (s *RelationshipService) SetConfirmationGoalHandler(handler func(context.Context, RelationshipAssessment) error) {
	s.confirmGoal = handler
}

func (s *RelationshipService) Assess(ctx context.Context, input RelationshipInput) (RelationshipAssessment, error) {
	if input.InstanceID == "" {
		input.InstanceID = "littly"
	}
	input.PersonID = strings.TrimSpace(input.PersonID)
	if input.Certainty == "" {
		input.Certainty = RelationshipSpeculative
	}
	if input.CreatedBy == "" {
		input.CreatedBy = "self"
	}
	refs := uniqueStrings(input.SourceEventIDs)
	if len(refs) == 0 {
		return RelationshipAssessment{}, fmt.Errorf("relationship assessment requires source events")
	}
	involved := false
	for _, ref := range refs {
		event, found, err := s.events.CurrentEvent(ctx, ref)
		if err != nil {
			return RelationshipAssessment{}, err
		}
		if !found || event.LifecycleStatus == store.EventDeleted || event.LifecycleStatus == store.EventRetracted {
			return RelationshipAssessment{}, fmt.Errorf("relationship evidence %q is missing or inactive", ref)
		}
		if eventInvolvesPerson(event, input.PersonID) {
			involved = true
		}
	}
	if !involved {
		return RelationshipAssessment{}, fmt.Errorf("relationship evidence does not involve person %q", input.PersonID)
	}
	now := s.clock.Now()
	assessment := RelationshipAssessment{
		ID: RelationshipAssessmentID(input.PersonID, input.Summary, refs), InstanceID: input.InstanceID, PersonID: input.PersonID,
		Tier: input.Tier, Relationship: input.Relationship, Boundaries: input.Boundaries, Brief: input.Brief, Summary: strings.TrimSpace(input.Summary),
		SourceEventIDs: refs, Certainty: input.Certainty, NeedsConfirmation: input.NeedsConfirmation,
		ConfirmationQuestion: strings.TrimSpace(input.ConfirmationQuestion), SupersedesID: strings.TrimSpace(input.SupersedesID),
		CreatedBy: input.CreatedBy, CreatedAt: now,
	}
	if assessment.Certainty == RelationshipSpeculative && assessment.ConfirmationQuestion != "" {
		assessment.NeedsConfirmation = true
	}
	if err := ValidateRelationshipAssessment(assessment); err != nil {
		return RelationshipAssessment{}, err
	}
	if err := s.social.PutRelationshipAssessment(ctx, assessment); err != nil {
		return RelationshipAssessment{}, err
	}
	person, found, err := s.social.Person(ctx, input.InstanceID, input.PersonID)
	if err != nil {
		return RelationshipAssessment{}, err
	}
	if !found {
		return RelationshipAssessment{}, fmt.Errorf("person %q does not exist", input.PersonID)
	}
	if assessment.Tier != "" {
		person.Tier = assessment.Tier
	}
	if assessment.Relationship != "" {
		person.Relationship = assessment.Relationship
	}
	if assessment.Boundaries != "" {
		person.Boundaries = assessment.Boundaries
	}
	if assessment.Brief != "" {
		person.Brief = assessment.Brief
	} else if assessment.Summary != "" {
		person.Brief = assessment.Summary
	}
	person.UpdatedAt = now
	if err := s.social.PutPerson(ctx, person); err != nil {
		return RelationshipAssessment{}, err
	}
	if assessment.NeedsConfirmation && s.confirmGoal != nil {
		if err := s.confirmGoal(ctx, assessment); err != nil {
			return RelationshipAssessment{}, err
		}
	}
	return assessment, nil
}

func (s *RelationshipService) Latest(ctx context.Context, instanceID, personID string) (RelationshipAssessment, bool, error) {
	items, err := s.social.RelationshipAssessments(ctx, instanceID, personID, 1)
	if err != nil || len(items) == 0 {
		return RelationshipAssessment{}, false, err
	}
	return items[0], true, nil
}

func RelationshipAssessmentID(personID, summary string, refs []string) string {
	sum := sha256.Sum256([]byte(personID + "\x00" + summary + "\x00" + strings.Join(refs, ",")))
	return fmt.Sprintf("rel_%x", sum[:12])
}

func eventInvolvesPerson(event store.SourceEvent, personID string) bool {
	if event.ActorID == personID || event.PeerID == personID {
		return true
	}
	for _, id := range event.SubjectIDs {
		if id == personID {
			return true
		}
	}
	for _, id := range event.ParticipantIDs {
		if id == personID {
			return true
		}
	}
	for _, id := range event.AudiencePeopleIDs {
		if id == personID {
			return true
		}
	}
	return false
}

func uniqueStrings(input []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, item := range input {
		item = strings.TrimSpace(item)
		if item != "" && !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	return out
}
