package persona

import (
	"context"

	"github.com/felinics/memoh/internal/littly/kernel"
)

// NowService is the narrow application operation behind an update_now tool.
// Tools may serialize arguments, but only this service applies validation and
// persistence semantics.
type NowService struct {
	store      Store
	clock      kernel.Clock
	instanceID string
}

func NewNowService(store Store, clock kernel.Clock, instanceID string) *NowService {
	if store == nil || clock == nil {
		panic("persona: now service requires store and clock")
	}
	if instanceID == "" {
		instanceID = "littly"
	}
	return &NowService{store: store, clock: clock, instanceID: instanceID}
}

func (s *NowService) Current(ctx context.Context) (NowState, error) {
	state, found, err := s.store.Now(ctx, s.instanceID)
	if err != nil {
		return NowState{}, err
	}
	if !found {
		state = NowState{InstanceID: s.instanceID}
	}
	return state, nil
}

func (s *NowService) UpdateNow(ctx context.Context, patch NowPatch) (NowState, error) {
	state, err := s.Current(ctx)
	if err != nil {
		return NowState{}, err
	}
	state, err = ApplyNowPatch(state, patch, s.clock.Now())
	if err != nil {
		return NowState{}, err
	}
	if err := s.store.PutNow(ctx, state); err != nil {
		return NowState{}, err
	}
	return state, nil
}

func (s *NowService) Render(ctx context.Context) (string, error) {
	state, err := s.Current(ctx)
	if err != nil {
		return "", err
	}
	return RenderNow(state), nil
}
