package app

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

// This file implements the fixed product rule of the 1+3 relationship shape.
//
// There is exactly one fixed primary position, and it is the existing "the one
// she likes" — the owner relationship that is already configured. This file does
// not create a second primary slot and never moves the primary on its own. In
// addition there are at most three priority positions, which may be empty and
// which she may adjust with evidence.
//
// Capacity, uniqueness and locking are enforced here, in one transaction, not by
// asking the model to behave. A slot is a maintenance-priority decision; it is
// not a claim about who matters most, and it is never announced to a contact.

// The position types live in store, because they are fields of the runtime state.
// These aliases keep the call sites in this package readable.
type (
	FocusCategory      = store.FocusCategory
	FocusState         = store.FocusState
	RelationshipFocus  = store.RelationshipFocus
)

const (
	FocusPrimary  = store.FocusPrimary
	FocusPriority = store.FocusPriority
	FocusActive   = store.FocusActive
	FocusCooling  = store.FocusCooling
	FocusDormant  = store.FocusDormant
)

// focusPriorityCapacity is the fixed product rule: three adjustable positions.
const focusPriorityCapacity = 3

// FocusChangeCooldown is the minimum interval between two automatic changes of
// the same relationship. It is a stability guardrail, not a claim about feelings.
const FocusChangeCooldown = 7 * 24 * time.Hour

// FocusReceipt reports what happened, including the state to show an operator.
type FocusReceipt struct {
	ResultKind string            `json:"result_kind"`
	ReasonCode string            `json:"reason_code"`
	Focus      []RelationshipFocus `json:"focus"`
}

// FocusResultKind values.
const (
	FocusChanged  = "changed"
	FocusRefused  = "refused"
	FocusNoop     = "unchanged"
)

// focusKey is the metadata key holding the positions.
const focusKey = "relationship_focus"

// RelationshipFocusList returns the positions in a stable order: the primary
// first, then the priorities by selection time.
func (s *Service) RelationshipFocusList() []RelationshipFocus {
	snapshot := s.st.Snapshot()
	out := append([]RelationshipFocus(nil), snapshot.RelationshipFocus...)
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Category == FocusPrimary) != (out[j].Category == FocusPrimary) {
			return out[i].Category == FocusPrimary
		}
		return out[i].SelectedAt.Before(out[j].SelectedAt)
	})
	return out
}

// primaryPersonID returns the configured favourite person. The primary position
// is derived from the existing owner relationship; it is not a separate choice
// this subsystem can make.
func (s *Service) primaryPersonID() string {
	st := s.st.Snapshot()
	for _, p := range st.People {
		if p.Relationship == "owner" {
			return p.ID
		}
	}
	if st.Person != nil {
		return st.Person.ID
	}
	return ""
}

// PrimaryFocus returns the fixed primary position, filling it from the existing
// configuration so no migration step is needed to start using it.
func (s *Service) PrimaryFocus() RelationshipFocus {
	personID := s.primaryPersonID()
	out := RelationshipFocus{
		AgentID: AgentSelfID, PersonID: personID, Category: FocusPrimary,
		State: FocusActive, Origin: "manual", Locked: true, Revision: 1,
	}
	// The fixed position is not a stored row; its "since" is as old as the
	// relationship itself. Leaving the zero time would render as year 1 in the
	// console, which reads as missing data rather than as "always".
	snapshot := s.st.Snapshot()
	if personID == OwnerID && snapshot.Person != nil && !snapshot.Person.CreatedAt.IsZero() {
		out.SelectedAt = snapshot.Person.CreatedAt
		out.ReviewedAt = snapshot.Person.CreatedAt
		out.ChangedAt = snapshot.Person.CreatedAt
	}
	return out
}

// SetPriorityFocus places one person in an adjustable position.
//
// capacity is checked inside the same state mutation that writes the change, so
// two concurrent placements cannot exceed the limit.
func (s *Service) SetPriorityFocus(ctx context.Context, personID, origin, rationale string, evidenceIDs []string, locked bool) (FocusReceipt, error) {
	personID = strings.TrimSpace(personID)
	if personID == "" {
		return FocusReceipt{ResultKind: FocusRefused, ReasonCode: ReasonInvalidScope}, nil
	}
	if personID == s.primaryPersonID() {
		// The fixed position already covers this person. A second row would
		// count them twice against the capacity.
		return FocusReceipt{ResultKind: FocusRefused, ReasonCode: "already_primary"}, nil
	}
	snapshot := s.st.Snapshot()
	if _, ok := snapshot.GetPerson(personID); !ok {
		return FocusReceipt{ResultKind: FocusRefused, ReasonCode: ReasonTargetMissing}, nil
	}
	if origin == "" {
		origin = "manual"
	}
	now := s.Now()
	err := s.st.Mutate(func(st *store.State) error {
		rows := st.RelationshipFocus
		for i, f := range rows {
			if f.PersonID != personID {
				continue
			}
			if f.Locked && origin == "agent" {
				return fmt.Errorf("focus_locked")
			}
			f.State = FocusActive
			f.ChangedAt = now
			f.ReviewedAt = now
			f.Revision++
			f.Origin = origin
			if rationale != "" {
				f.Rationale = rationale
			}
			if len(evidenceIDs) > 0 {
				f.EvidenceIDs = evidenceIDs
			}
			if origin == "manual" {
				f.Locked = locked
			}
			rows[i] = f
			st.RelationshipFocus = rows
			return nil
		}
		used := 0
		for _, f := range rows {
			if f.Category == FocusPriority && f.State != FocusDormant {
				used++
			}
		}
		if used >= focusPriorityCapacity {
			// Refusing here, inside the transaction, is the only place the
			// capacity can be guaranteed.
			return fmt.Errorf("focus_capacity")
		}
		rows = append(rows, RelationshipFocus{
			AgentID: AgentSelfID, PersonID: personID, Category: FocusPriority,
			State: FocusActive, Origin: origin, Locked: locked && origin == "manual",
			Revision: 1, SelectedAt: now, ReviewedAt: now, ChangedAt: now,
			Rationale: rationale, EvidenceIDs: evidenceIDs,
		})
		st.RelationshipFocus = rows
		return nil
	})
	if err != nil {
		code := err.Error()
		switch {
		case strings.Contains(code, "focus_capacity"):
			return FocusReceipt{ResultKind: FocusRefused, ReasonCode: "capacity_reached", Focus: s.RelationshipFocusList()}, nil
		case strings.Contains(code, "focus_locked"):
			return FocusReceipt{ResultKind: FocusRefused, ReasonCode: "locked", Focus: s.RelationshipFocusList()}, nil
		default:
			return FocusReceipt{}, err
		}
	}
	return FocusReceipt{ResultKind: FocusChanged, ReasonCode: ReasonOK, Focus: s.RelationshipFocusList()}, nil
}

// ReleasePriorityFocus takes a person out of the adjustable positions.
//
// It does not delete the person, the events, the shared history, an explicit
// boundary or an unfinished promise. Only the automatic maintenance priority and
// the context budget change.
func (s *Service) ReleasePriorityFocus(ctx context.Context, personID, reason string) (FocusReceipt, error) {
	personID = strings.TrimSpace(personID)
	now := s.Now()
	found := false
	if err := s.st.Mutate(func(st *store.State) error {
		rows := st.RelationshipFocus
		kept := make([]RelationshipFocus, 0, len(rows))
		for _, f := range rows {
			if f.PersonID != personID || f.Category != FocusPriority {
				kept = append(kept, f)
				continue
			}
			if f.Locked {
				return fmt.Errorf("focus_locked")
			}
			found = true
			// The position becomes dormant rather than disappearing: a dormant
			// row is how she remembers that this person used to be close.
			f.State = FocusDormant
			f.ChangedAt = now
			f.Revision++
			if reason != "" {
				f.Rationale = reason
			}
			kept = append(kept, f)
		}
		if !found {
			return fmt.Errorf("focus_missing")
		}
		st.RelationshipFocus = kept
		return nil
	}); err != nil {
		code := err.Error()
		if strings.Contains(code, "focus_locked") {
			return FocusReceipt{ResultKind: FocusRefused, ReasonCode: "locked", Focus: s.RelationshipFocusList()}, nil
		}
		if strings.Contains(code, "focus_missing") {
			return FocusReceipt{ResultKind: FocusRefused, ReasonCode: ReasonTargetMissing}, nil
		}
		return FocusReceipt{}, err
	}
	return FocusReceipt{ResultKind: FocusChanged, ReasonCode: ReasonOK, Focus: s.RelationshipFocusList()}, nil
}

// SetFocusLock locks or unlocks one adjustable position. A locked position
// cannot be changed by the agent; an operator can still change it explicitly.
func (s *Service) SetFocusLock(ctx context.Context, personID string, locked bool) (FocusReceipt, error) {
	personID = strings.TrimSpace(personID)
	if err := s.st.Mutate(func(st *store.State) error {
		rows := st.RelationshipFocus
		for i, f := range rows {
			if f.PersonID != personID || f.Category != FocusPriority {
				continue
			}
			f.Locked = locked
			f.Revision++
			// A lock toggle is not a change of the position, so it must not
			// restart the agent cooldown: an operator who unlocks to let her
			// adjust the position would otherwise block that adjustment.
			f.ReviewedAt = s.Now()
			rows[i] = f
			st.RelationshipFocus = rows
			return nil
		}
		return fmt.Errorf("focus_missing")
	}); err != nil {
		return FocusReceipt{ResultKind: FocusRefused, ReasonCode: ReasonTargetMissing}, nil
	}
	return FocusReceipt{ResultKind: FocusChanged, ReasonCode: ReasonOK, Focus: s.RelationshipFocusList()}, nil
}

// ProposeFocusChange is the agent's path to adjust a position. It validates the
// lock, the cooldown and the evidence; it never touches the primary.
func (s *Service) ProposeFocusChange(ctx context.Context, personID, rationale string, evidenceIDs []string) (FocusReceipt, error) {
	if len(evidenceIDs) == 0 {
		return FocusReceipt{ResultKind: FocusRefused, ReasonCode: ReasonNoEvidence}, nil
	}
	if personID == s.primaryPersonID() {
		return FocusReceipt{ResultKind: FocusRefused, ReasonCode: "primary_is_fixed"}, nil
	}
	for _, f := range s.RelationshipFocusList() {
		if f.PersonID != personID || f.Category != FocusPriority {
			continue
		}
		if f.Locked {
			return FocusReceipt{ResultKind: FocusRefused, ReasonCode: "locked", Focus: s.RelationshipFocusList()}, nil
		}
		// The cooldown applies to the agent, never to an operator action.
		if !f.ChangedAt.IsZero() && s.Now().Sub(f.ChangedAt) < FocusChangeCooldown {
			return FocusReceipt{ResultKind: FocusRefused, ReasonCode: "cooldown", Focus: s.RelationshipFocusList()}, nil
		}
	}
	return s.SetPriorityFocus(ctx, personID, "agent", rationale, evidenceIDs, false)
}

// FocusForPerson reports the position a person holds, if any. It is used to
// decide how much relationship context a turn may assemble.
func (s *Service) FocusForPerson(personID string) (RelationshipFocus, bool) {
	if personID == "" {
		return RelationshipFocus{}, false
	}
	if personID == s.primaryPersonID() {
		return s.PrimaryFocus(), true
	}
	for _, f := range s.RelationshipFocusList() {
		if f.PersonID == personID && f.Category == FocusPriority && f.State != FocusDormant {
			return f, true
		}
	}
	return RelationshipFocus{}, false
}
