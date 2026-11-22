package app

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

const (
	TierStranger     = "stranger"
	TierAcquaintance = "acquaintance"
	TierFriend       = "friend"
	TierIntimate     = "intimate"
	TierArchived     = "archived"
	TierBlocked      = "blocked"
)

type RecallCandidate struct {
	PersonID string   `json:"people_id"`
	Name     string   `json:"name"`
	Tier     string   `json:"tier"`
	Channel  string   `json:"channel"`
	LastSeen string   `json:"last_seen"`
	Brief    string   `json:"brief"`
	Score    float64  `json:"score"`
	Memories []string `json:"memories"`
}

func protected(p store.Person) bool {
	return p.Relationship == "owner" || p.Important || p.Tier == TierFriend || p.Tier == TierIntimate
}

// EnsureContact maps a channel identity to one of her people. Unknown senders
// become strangers (identity row only); archived contacts are NOT auto-restored.
func (s *Service) EnsureContact(channel, externalID, displayName string) (store.Person, error) {
	channel = strings.TrimSpace(channel)
	externalID = strings.TrimSpace(externalID)
	if channel == "" {
		channel = "web"
	}
	if externalID == "" {
		externalID = "owner"
	}
	if p, ok := s.st.FindPersonByChannel(channel, externalID); ok {
		return p, nil
	}
	if channel == "web" && externalID == "owner" {
		return s.Person(), nil
	}
	if displayName == "" {
		displayName = externalID
	}
	now := nowUTC()
	p := store.Person{
		ID: store.NewID("p"), DisplayName: displayName, Nickname: "", Timezone: s.Person().Timezone,
		Channel: channel, ExternalID: externalID, Tier: TierStranger, Relationship: "stranger",
		Closeness: 10, Important: false, CardMode: "summary", CreatedAt: now, UpdatedAt: now,
	}
	err := s.st.Mutate(func(st *store.State) error {
		for _, existing := range st.People {
			if existing.Channel == channel && existing.ExternalID == externalID {
				p = existing
				return nil
			}
		}
		st.People = append(st.People, p)
		return nil
	})
	return p, err
}

// TouchInteraction records an interaction with a person.
//
// The origin decides whether this counts as a human exchange. Only a human
// origin advances LastHumanInteractionAt: a background task, an automatic
// delivery or a system-composed message must never make it look as if the
// person had just spoken.
//
// The optional argument keeps older call sites working. When it is omitted
// the interaction is treated as human input, which is what every legacy call
// site did.
func (s *Service) TouchInteraction(peopleID string, origin ...string) (store.Person, error) {
	now := s.Now()
	kind := store.MessageOriginHuman
	if len(origin) > 0 && strings.TrimSpace(origin[0]) != "" {
		kind = origin[0]
	}
	human := kind == store.MessageOriginHuman
	var out store.Person
	err := s.st.Mutate(func(st *store.State) error {
		for i := range st.People {
			if st.People[i].ID != peopleID {
				continue
			}
			p := &st.People[i]
			p.InteractionCount++
			p.LastInteractionAt = &now
			if human {
				p.LastHumanInteractionAt = &now
				p.LastHumanChannel = p.Channel
			}
			p.UpdatedAt = now
			if p.Tier == TierStranger && p.InteractionCount >= 3 {
				p.Tier = TierAcquaintance
				p.Relationship = "acquaintance"
				p.Closeness = 25
				p.CardMode = "summary"
				if p.Brief == "" {
					p.Brief = "聊过几次，还在认识"
				}
			}
			if p.Tier == TierAcquaintance && p.InteractionCount >= 20 && now.Sub(p.CreatedAt) >= 14*24*time.Hour {
				p.Tier = TierFriend
				p.Relationship = "friend"
				p.Closeness = maxInt(p.Closeness, 55)
				p.CardMode = "full"
				p.CardPath = "people/" + p.ID + ".md"
			}
			if p.Important && p.Tier != TierIntimate && p.Tier != TierFriend {
				p.Tier = TierFriend
				p.CardMode = "full"
				p.CardPath = "people/" + p.ID + ".md"
			}
			out = *p
			break
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	if out.CardPath != "" {
		if _, err := s.vault.WritePersonCard(out, s.recentNotes(out.ID)); err != nil {
			return out, err
		}
	}
	if err := s.rebuildAcquaintances(); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Service) rebuildAcquaintances() error {
	var people []store.Person
	_ = s.st.View(func(st *store.State) error { people = append(people, st.People...); return nil })
	return s.vault.RebuildAcquaintances(people)
}

func (s *Service) recentNotes(peopleID string) []string {
	var out []string
	_ = s.st.View(func(st *store.State) error {
		for i := len(st.Memories) - 1; i >= 0 && len(out) < 5; i-- {
			m := st.Memories[i]
			if contains(m.PeopleIDs, peopleID) {
				out = append(out, m.Title)
			}
		}
		return nil
	})
	return out
}

func (s *Service) SetImportant(peopleID string, important bool) error {
	now := s.Now()
	err := s.st.Mutate(func(st *store.State) error {
		for i := range st.People {
			if st.People[i].ID != peopleID {
				continue
			}
			p := &st.People[i]
			p.Important = important
			p.UpdatedAt = now
			if important {
				p.Tier = TierFriend
				p.Relationship = "friend"
				p.CardMode = "full"
				p.CardPath = "people/" + p.ID + ".md"
			}
			return nil
		}
		return fmt.Errorf("person not found")
	})
	if err != nil {
		return err
	}
	if p, ok := s.st.GetPerson(peopleID); ok {
		if _, err := s.vault.WritePersonCard(p, s.recentNotes(peopleID)); err != nil {
			return err
		}
	}
	return s.rebuildAcquaintances()
}

// SetPersonTimezone records the time zone a person is actually in.
//
// It exists for channels that carry no client time zone, such as WeChat.
// The zone is only ever set explicitly: nothing infers a location from an IP
// address, a language, a data centre or the server's own zone. An empty name
// clears the explicit zone and returns the person to "unknown".
func (s *Service) SetPersonTimezone(peopleID, timezone string) (store.Person, error) {
	name := strings.TrimSpace(timezone)
	if name != "" {
		if _, err := time.LoadLocation(name); err != nil {
			return store.Person{}, fmt.Errorf("unknown timezone %q", name)
		}
	}
	now := s.Now()
	var out store.Person
	err := s.st.Mutate(func(st *store.State) error {
		for i := range st.People {
			if st.People[i].ID != peopleID {
				continue
			}
			p := &st.People[i]
			p.TimezoneExplicit = name != ""
			if name != "" {
				p.Timezone = name
			}
			p.UpdatedAt = now
			out = *p
			return nil
		}
		return fmt.Errorf("person not found")
	})
	if err != nil {
		return out, err
	}
	if out.CardPath != "" {
		if _, err := s.vault.WritePersonCard(out, s.recentNotes(out.ID)); err != nil {
			return out, err
		}
	}
	return out, s.rebuildAcquaintances()
}

// Archive moves a contact to the recycle bin. Memories stay; the card is moved
// to _history and the aggregate row disappears.
// SetTier manually adjusts a relationship tier. Archiving/restoring keeps its
// dedicated paths so the recycle-bin metadata stays correct.
func (s *Service) SetTier(peopleID, tier string) (store.Person, error) {
	allowed := map[string]bool{TierStranger: true, TierAcquaintance: true, TierFriend: true, TierIntimate: true}
	if !allowed[tier] {
		return store.Person{}, fmt.Errorf("unsupported tier %q", tier)
	}
	now := nowUTC()
	var out store.Person
	err := s.st.Mutate(func(st *store.State) error {
		for i := range st.People {
			p := &st.People[i]
			if p.ID != peopleID {
				continue
			}
			if p.Relationship == "owner" {
				return fmt.Errorf("owner tier cannot be changed")
			}
			p.Tier = tier
			p.Relationship = tier
			p.Important = tier == TierFriend || tier == TierIntimate || p.Important
			switch tier {
			case TierFriend, TierIntimate:
				p.CardMode = "full"
				p.CardPath = "people/" + p.ID + ".md"
			default:
				p.CardMode = "summary"
			}
			p.UpdatedAt = now
			out = *p
			return nil
		}
		return fmt.Errorf("person not found")
	})
	if err != nil {
		return store.Person{}, err
	}
	if out.CardMode == "full" {
		if _, err := s.vault.WritePersonCard(out, s.recentNotes(out.ID)); err != nil {
			return out, err
		}
	}
	if err := s.rebuildAcquaintances(); err != nil {
		return out, err
	}
	err = s.st.Mutate(func(st *store.State) error {
		s.st.AppendEvent(st, "people", "关系调整："+out.DisplayName, tier, out.ID, "")
		return nil
	})
	return out, err
}

func (s *Service) Archive(peopleID, reason string) error {
	now := nowUTC()
	var p store.Person
	_ = s.st.View(func(st *store.State) error {
		for i := range st.People {
			if st.People[i].ID == peopleID {
				p = st.People[i]
			}
		}
		return nil
	})
	if p.ID == "" {
		return fmt.Errorf("person not found")
	}
	if p.Relationship == "owner" {
		return fmt.Errorf("owner cannot be archived")
	}
	err := s.st.Mutate(func(st *store.State) error {
		for i := range st.People {
			if st.People[i].ID == peopleID {
				st.People[i].Tier = TierArchived
				st.People[i].CardMode = "archived"
				st.People[i].ArchivedAt = &now
				st.People[i].ArchiveReason = reason
				st.People[i].UpdatedAt = now
				break
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := s.rebuildAcquaintances(); err != nil {
		return err
	}
	if p.CardPath != "" {
		if err := s.vaultMoveCardToHistory(p.ID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) vaultMoveCardToHistory(peopleID string) error {
	from, err := s.vault.safePath("people/" + peopleID + ".md")
	if err != nil {
		return err
	}
	to, err := s.vault.safePath("_history/people/" + peopleID + "/" + time.Now().UTC().Format("2006-01-02") + ".md")
	if err != nil {
		return err
	}
	if err := ensureDir(to); err != nil {
		return err
	}
	return moveFile(from, to)
}

// Restore brings an archived person back. It is always an explicit action.
func (s *Service) Restore(peopleID string) (store.Person, error) {
	now := nowUTC()
	var out store.Person
	err := s.st.Mutate(func(st *store.State) error {
		for i := range st.People {
			if st.People[i].ID != peopleID {
				continue
			}
			p := &st.People[i]
			if p.Tier != TierArchived {
				return fmt.Errorf("person is not archived")
			}
			p.Tier = TierAcquaintance
			p.Relationship = "acquaintance"
			p.CardMode = "summary"
			p.RestoredAt = &now
			p.RestoreCount++
			p.ArchivedAt = nil
			p.ArchiveReason = ""
			p.UpdatedAt = now
			out = *p
			return nil
		}
		return fmt.Errorf("person not found")
	})
	if err != nil {
		return out, err
	}
	if err := s.rebuildAcquaintances(); err != nil {
		return out, err
	}
	_, err = s.SubmitMemory(context.Background(), MemoryCommand{
		Intent: IntentObserve, Title: "想起了 " + out.DisplayName,
		Body: "我在回收站里找到了 " + out.DisplayName + "。",
		Domain: "life", Kind: "episodic", Assertion: "event",
		Importance: 3, Visibility: "relationship", VisibilityPeopleID: out.ID,
		PeopleIDs: []string{out.ID}, EventTime: now, EventTimeKnown: true,
		TimePrecision: store.PrecisionMinute, Origin: "recycle_bin",
	})
	return out, err
}

// Recall searches the recycle bin (and active people) by name/alias/brief and
// memory snippets. It never auto-restores.
func (s *Service) Recall(query string, limit int) []RecallCandidate {
	return s.RecallFor(query, "", limit)
}

func (s *Service) RecallFor(query, viewer string, limit int) []RecallCandidate {
	if limit <= 0 {
		limit = 5
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	tokens := tokenize(q)
	var out []RecallCandidate
	_ = s.st.View(func(st *store.State) error {
		for _, p := range st.People {
			if viewer != "" && p.ID != viewer {
				continue
			}
			hay := strings.ToLower(p.DisplayName + " " + strings.Join(p.Aliases, " ") + " " + p.Brief + " " + p.Notes)
			score := 0.0
			if strings.Contains(hay, q) {
				score += 3
			}
			for _, t := range tokens {
				if strings.Contains(hay, t) {
					score += 0.5
				}
			}
			var memTitles []string
			for i := len(st.Memories) - 1; i >= 0 && len(memTitles) < 3; i-- {
				m := st.Memories[i]
				if memoryVisible(m, viewer) && contains(m.PeopleIDs, p.ID) && (strings.Contains(strings.ToLower(m.Title+m.Body), q) || score > 0) {
					if strings.Contains(strings.ToLower(m.Title+m.Body), q) {
						score += 0.8
					}
					memTitles = append(memTitles, m.Title)
				}
			}
			if score <= 0 {
				continue
			}
			last := ""
			if p.LastInteractionAt != nil {
				last = p.LastInteractionAt.Format("2006-01-02")
			}
			out = append(out, RecallCandidate{PersonID: p.ID, Name: p.DisplayName, Tier: p.Tier, Channel: p.Channel, LastSeen: last, Brief: p.Brief, Score: score, Memories: memTitles})
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (s *Service) PersonCard(peopleID string) (store.Person, string) {
	p, ok := s.st.GetPerson(peopleID)
	if !ok {
		return p, ""
	}
	path, err := s.vault.safePath("people/" + p.ID + ".md")
	if err != nil {
		return p, ""
	}
	b, err := readFile(path)
	if err != nil {
		return p, ""
	}
	return p, string(b)
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
