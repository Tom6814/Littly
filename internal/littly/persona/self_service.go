package persona

import (
	"context"
	"fmt"
	"strings"

	"github.com/felinics/memoh/internal/littly/kernel"
)

// SelfService owns the only write path for versioned self-text. It is small on
// purpose: a growth proposal may be activated, but immutable base text cannot
// be rewritten by the model or by a background job.
type SelfService struct {
	store      Store
	clock      kernel.Clock
	instanceID string
}

func NewSelfService(store Store, clock kernel.Clock, instanceID string) *SelfService {
	if store == nil || clock == nil {
		panic("persona: self service requires store and clock")
	}
	if instanceID == "" {
		instanceID = "littly"
	}
	return &SelfService{store: store, clock: clock, instanceID: instanceID}
}

func (s *SelfService) EnsureSeeded(ctx context.Context, immutableBase string) (SelfState, error) {
	state, found, err := s.store.Self(ctx, s.instanceID)
	if err != nil || found {
		return state, err
	}
	state = SelfState{InstanceID: s.instanceID, ImmutableBase: strings.TrimSpace(immutableBase), Version: 1, UpdatedAt: s.clock.Now()}
	if err := ValidateSelfState(state); err != nil {
		return SelfState{}, err
	}
	return state, s.store.PutSelf(ctx, state)
}

func (s *SelfService) Current(ctx context.Context) (SelfState, error) {
	state, found, err := s.store.Self(ctx, s.instanceID)
	if err != nil {
		return SelfState{}, err
	}
	if !found {
		return SelfState{}, fmt.Errorf("self state for %q is not seeded", s.instanceID)
	}
	return state, nil
}

// Rollback returns to a complete historical snapshot by creating a new head
// version. History remains append-only: restoring who she was never erases the
// fact that a later self-understanding existed.
func (s *SelfService) Rollback(ctx context.Context, targetVersion int64) (SelfState, error) {
	current, err := s.Current(ctx)
	if err != nil {
		return SelfState{}, err
	}
	revisions, err := s.store.SelfRevisions(ctx, s.instanceID, 200)
	if err != nil {
		return SelfState{}, err
	}
	var target *SelfState
	for index := range revisions {
		if revisions[index].Version == targetVersion {
			target = &revisions[index]
			break
		}
	}
	if target == nil {
		return SelfState{}, fmt.Errorf("self revision %d not found", targetVersion)
	}
	restored := *target
	restored.InstanceID = s.instanceID
	restored.Version = current.Version + 1
	restored.UpdatedAt = s.clock.Now()
	if err := ValidateSelfState(restored); err != nil {
		return SelfState{}, err
	}
	ok, err := s.store.PutSelfIfVersion(ctx, restored, current.Version)
	if err != nil {
		return SelfState{}, err
	}
	if !ok {
		return SelfState{}, fmt.Errorf("self state changed during rollback (base version %d)", current.Version)
	}
	return restored, nil
}

// Revisions returns complete snapshots newest-first for audit, diff and
// rollback decisions.
func (s *SelfService) Revisions(ctx context.Context, limit int) ([]SelfState, error) {
	return s.store.SelfRevisions(ctx, s.instanceID, limit)
}

// ApplyGrowthProposal activates one validated revision proposal as a local
// patch. BaseVersion is an optimistic-concurrency check: a stale reflective
// pass must not overwrite newer self-understanding. no_change/observation are
// completed records and deliberately do not touch SELF.
func (s *SelfService) ApplyGrowthProposal(ctx context.Context, proposalID string) (SelfState, error) {
	proposal, found, err := s.store.GrowthProposal(ctx, proposalID)
	if err != nil {
		return SelfState{}, err
	}
	if !found {
		return SelfState{}, fmt.Errorf("growth proposal %q not found", proposalID)
	}
	if proposal.InstanceID != s.instanceID {
		return SelfState{}, fmt.Errorf("growth proposal %q belongs to another instance", proposalID)
	}
	if proposal.Status != GrowthShadow {
		return SelfState{}, fmt.Errorf("growth proposal %q is not in shadow state", proposalID)
	}
	if proposal.Outcome != GrowthOutcomeRevision {
		proposal.Status = GrowthCompleted
		if err := s.store.PutGrowthProposal(ctx, proposal); err != nil {
			return SelfState{}, err
		}
		return s.Current(ctx)
	}
	state, err := s.Current(ctx)
	if err != nil {
		return SelfState{}, err
	}
	baseVersion := state.Version
	if proposal.BaseVersion != 0 && proposal.BaseVersion != state.Version {
		// The self write and proposal status write are two rows. If a crash happened
		// between them, the already-patched current snapshot is the idempotent
		// completion proof; repair the audit status instead of applying twice.
		if proposal.BaseVersion < state.Version && strings.TrimSpace(state.PublicAddendum) == strings.TrimSpace(proposal.PublicSelfDraft) {
			proposal.Status = GrowthApplied
			if err := s.store.PutGrowthProposal(ctx, proposal); err != nil {
				return SelfState{}, err
			}
			return state, nil
		}
		return SelfState{}, fmt.Errorf("growth proposal base version %d is stale; current self version is %d", proposal.BaseVersion, state.Version)
	}
	patched, diff, err := ApplySelfPatches(state.PublicAddendum, proposal.Patches)
	if err != nil {
		return SelfState{}, err
	}
	_ = diff // The complete before/after snapshots carry the audit truth.
	state.PublicAddendum = patched
	// PrivateNotes are the proposal's audit notes, not a patch surface. Keeping
	// private self untouched here prevents a weekly reflective pass from
	// wholesale-rewriting either visibility layer.
	state.Version++
	state.UpdatedAt = s.clock.Now()
	if err := ValidateSelfState(state); err != nil {
		return SelfState{}, err
	}
	ok, err := s.store.PutSelfIfVersion(ctx, state, baseVersion)
	if err != nil {
		return SelfState{}, err
	}
	if !ok {
		return SelfState{}, fmt.Errorf("self state changed while applying growth proposal (base version %d)", baseVersion)
	}
	proposal.Status = GrowthApplied
	proposal.PublicSelfDraft = state.PublicAddendum
	if err := s.store.PutGrowthProposal(ctx, proposal); err != nil {
		return SelfState{}, err
	}
	return state, nil
}
