package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/felinics/memoh/internal/littly/store"
)

// Heart traces are what she wrote down about one particular person: a moment, a
// thing she noticed, something she felt and did not say.
//
// Three rules are enforced here rather than asked for in a prompt:
//
//  1. A trace belongs to exactly one person, and only that person's conversation
//     can load it. An operator reading the list cannot widen that: the read path
//     and the prompt path are different functions.
//  2. A trace is not a whisper. Whispers are hers alone; a trace is about a
//     relationship. This file never reads whisper storage, so recording a trace
//     can never surface a whisper to a contact.
//  3. A trace written by the background is not evidence for anything. It is not
//     added to any memory's evidence set, because a restatement is not an
//     independent source.

// AppendHeartTrace records one trace.
func (s *Service) AppendHeartTrace(ctx context.Context, personID, body string, evidenceIDs []string) (store.HeartTrace, error) {
	personID = strings.TrimSpace(personID)
	body = strings.TrimSpace(body)
	if personID == "" || body == "" {
		return store.HeartTrace{}, fmt.Errorf("heart trace needs a person and a body")
	}
	snapshot := s.st.Snapshot()
	if _, ok := snapshot.GetPerson(personID); !ok {
		return store.HeartTrace{}, fmt.Errorf("unknown person %q", personID)
	}
	trace := store.HeartTrace{
		ID: store.NewID("ht"), PersonID: personID, Body: body,
		EvidenceIDs: evidenceIDs, CreatedAt: s.Now(),
	}
	if err := s.st.Mutate(func(st *store.State) error {
		st.HeartTraces = append(st.HeartTraces, trace)
		return nil
	}); err != nil {
		return store.HeartTrace{}, err
	}
	return trace, nil
}

// HeartTracesFor lists the traces about one person, newest first. This is the
// operator's read path; it is not what the prompt uses.
func (s *Service) HeartTracesFor(personID string) []store.HeartTrace {
	snapshot := s.st.Snapshot()
	out := make([]store.HeartTrace, 0, 4)
	for i := len(snapshot.HeartTraces) - 1; i >= 0; i-- {
		if snapshot.HeartTraces[i].PersonID == personID {
			out = append(out, snapshot.HeartTraces[i])
		}
	}
	return out
}

// heartTracesForPrompt returns the traces the current turn may see.
//
// The audience has to be the person the trace is about. An internal turn sees
// none of them: her private thinking is not the place where a relationship trace
// becomes quotable to someone else.
func (s *Service) heartTracesForPrompt(scope TurnScope) []store.HeartTrace {
	if scope.Internal || scope.AudienceID == "" {
		return nil
	}
	snapshot := s.st.Snapshot()
	out := make([]store.HeartTrace, 0, 3)
	// Newest few only; an old trace is history, not live context.
	for i := len(snapshot.HeartTraces) - 1; i >= 0 && len(out) < 3; i-- {
		trace := snapshot.HeartTraces[i]
		if trace.PersonID == scope.AudienceID && strings.TrimSpace(trace.Body) != "" {
			out = append(out, trace)
		}
	}
	return out
}

// DeleteHeartTrace removes one trace. It is the only destructive operation, and
// it exists because a trace written about the wrong person must be removable.
func (s *Service) DeleteHeartTrace(id string) error {
	id = strings.TrimSpace(id)
	return s.st.Mutate(func(st *store.State) error {
		kept := make([]store.HeartTrace, 0, len(st.HeartTraces))
		found := false
		for _, trace := range st.HeartTraces {
			if trace.ID == id {
				found = true
				continue
			}
			kept = append(kept, trace)
		}
		if !found {
			return fmt.Errorf("heart_trace_missing")
		}
		st.HeartTraces = kept
		return nil
	})
}

// SaveInsight stores a conclusion without telling anybody.
//
// The function has no delivery path: it writes a card and returns. Sharing is a
// separate act, so "生成卡片会给你发消息" is impossible by construction rather
// than by prompt discipline.
func (s *Service) SaveInsight(ctx context.Context, title, body string, peopleIDs, evidenceIDs []string) (store.InsightCard, error) {
	title = strings.TrimSpace(title)
	body = strings.TrimSpace(body)
	if title == "" || body == "" {
		return store.InsightCard{}, fmt.Errorf("insight needs a title and a body")
	}
	card := store.InsightCard{
		ID: store.NewID("ic"), Title: title, Body: body,
		PeopleIDs: peopleIDs, EvidenceIDs: evidenceIDs,
		Status: "saved", CreatedAt: s.Now(),
	}
	if err := s.st.Mutate(func(st *store.State) error {
		st.InsightCards = append(st.InsightCards, card)
		return nil
	}); err != nil {
		return store.InsightCard{}, err
	}
	return card, nil
}

// InsightCards lists saved cards, newest first. Reading is not sharing.
func (s *Service) InsightCards() []store.InsightCard {
	snapshot := s.st.Snapshot()
	out := make([]store.InsightCard, 0, len(snapshot.InsightCards))
	for i := len(snapshot.InsightCards) - 1; i >= 0; i-- {
		out = append(out, snapshot.InsightCards[i])
	}
	return out
}

// ShareInsight marks a card as shared with a person.
//
// It records the decision; it does not send anything. Delivery remains the
// caller's separate action, so sharing a conclusion can never be an accidental
// side effect of drawing it.
func (s *Service) ShareInsight(ctx context.Context, id, personID string) (store.InsightCard, error) {
	id = strings.TrimSpace(id)
	personID = strings.TrimSpace(personID)
	if id == "" {
		return store.InsightCard{}, fmt.Errorf("insight id is required")
	}
	if personID != "" {
		snapshot := s.st.Snapshot()
		if _, ok := snapshot.GetPerson(personID); !ok {
			return store.InsightCard{}, fmt.Errorf("unknown person %q", personID)
		}
	}
	var out store.InsightCard
	err := s.st.Mutate(func(st *store.State) error {
		for i, card := range st.InsightCards {
			if card.ID != id {
				continue
			}
			if card.Status == "dismissed" {
				return fmt.Errorf("insight_dismissed")
			}
			now := s.Now()
			card.Status = "shared"
			card.SharedAt = &now
			if personID != "" && !containsString(card.PeopleIDs, personID) {
				card.PeopleIDs = append(card.PeopleIDs, personID)
			}
			st.InsightCards[i] = card
			out = card
			return nil
		}
		return fmt.Errorf("insight_missing")
	})
	if err != nil {
		return store.InsightCard{}, err
	}
	return out, nil
}

// DismissInsight drops a card from the recommendation list.
func (s *Service) DismissInsight(id string) error {
	id = strings.TrimSpace(id)
	return s.st.Mutate(func(st *store.State) error {
		for i, card := range st.InsightCards {
			if card.ID == id {
				st.InsightCards[i].Status = "dismissed"
				return nil
			}
		}
		return fmt.Errorf("insight_missing")
	})
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
