// Package memory owns the boundary between what happened, what she remembers,
// and what may be visible to the current audience. Retrieval is lexical-first
// and provenance-preserving; a memory must never become an anonymous vibe.
package memory

import (
	"context"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tom6814/littly/internal/littly/store"
)

// Viewer describes who the current recall is for. Internal is reserved for
// Dream/Growth/debug jobs acting as her own interior process; ordinary chat
// must never mark itself internal merely to broaden recall.
type Viewer struct {
	PeopleID       string
	ConversationID string
	Internal       bool
	// AliasIDs are verified external pseudo-identities already proven to belong
	// to PeopleID. Unverified channel ids must never be inserted here.
	AliasIDs []string
}

// AudienceVisible enforces the fail-closed audience boundary (SPEC §5). It is
// a server-side rule, not a prompt instruction the model is trusted to follow.
func AudienceVisible(event store.SourceEvent, viewer Viewer) bool {
	return audienceVisible(event.AudienceScope, event.AudiencePeopleIDs, event.ConversationID, viewer)
}

func audienceVisible(scope string, peopleIDs []string, conversationID string, viewer Viewer) bool {
	if viewer.Internal {
		return true
	}
	switch scope {
	case store.AudienceAgentPublic:
		return true
	case store.AudienceDyadPrivate:
		if viewer.PeopleID == "" && len(viewer.AliasIDs) == 0 {
			return false
		}
		for _, id := range peopleIDs {
			if id == viewer.PeopleID {
				return true
			}
			for _, alias := range viewer.AliasIDs {
				if id == alias {
					return true
				}
			}
		}
		return false
	case store.AudienceGroupShared:
		return viewer.ConversationID != "" && viewer.ConversationID == conversationID
	case store.AudienceAgentPrivate, store.AudienceUnknownScope, "":
		return false
	default:
		return false
	}
}

// RecallQuery selects lexical memory candidates for one audience.
type RecallQuery struct {
	// InstanceID is the single Littly instance whose archive is being queried.
	InstanceID string
	Viewer     Viewer
	Text       string
	Limit      int
	MinScore   float64
	ScanLimit  int
}

// RecallItem is one memory cue with its provenance. SourceEventID is metadata
// for audit/projection invalidation; it is not meant to be rendered into the
// model-facing narrative as machine noise.
type RecallItem struct {
	SourceEventID  string
	SourceEventIDs []string
	TurnID         string
	Text           string
	OccurredAt     time.Time
	OccurredAtEnd  time.Time
	TimePrecision  string
	AudienceScope  string
	Score          float64
	Uncertain      bool
}

// LexicalRecaller recalls directly from current source-event projections. It
// is deliberately simple and explainable: no cloud embedding, no hidden state,
// and no promotion of external knowledge into memory.
type LexicalRecaller struct {
	Store store.EventStore
}

func NewLexicalRecaller(eventStore store.EventStore) *LexicalRecaller {
	if eventStore == nil {
		panic("memory: nil event store")
	}
	return &LexicalRecaller{Store: eventStore}
}

func (r *LexicalRecaller) Recall(ctx context.Context, query RecallQuery) ([]RecallItem, error) {
	if query.InstanceID == "" {
		query.InstanceID = "littly"
	}
	if query.Limit <= 0 {
		query.Limit = 8
	}
	if query.ScanLimit <= 0 {
		query.ScanLimit = 500
	}
	if query.MinScore <= 0 {
		query.MinScore = 0.2
	}
	events, err := r.Store.CurrentEvents(ctx, store.EventQuery{
		PersonID:  query.InstanceID,
		Kinds:     []string{store.EventKindMessage},
		Roles:     []string{"user", "assistant"},
		Limit:     query.ScanLimit,
		Ascending: false,
	})
	if err != nil {
		return nil, err
	}
	terms := lexicalTerms(query.Text)
	socialRecall := episodicSocialRecallQuery(query.Text)
	recentDyadSlots := 2
	out := []RecallItem{}
	for _, event := range events {
		if !AudienceVisible(event, query.Viewer) {
			continue
		}
		score := lexicalScore(terms, event.Content)
		if len(terms) > 0 && score < query.MinScore {
			// A question about who someone is, what they said, or what happened
			// before is already episodic evidence of intent. In that narrow case,
			// the latest audience-visible dyad episodes are legitimate working
			// memory even when they do not share keywords with the question. This
			// is not a semantic-memory bypass: the cue remains a cited raw episode,
			// and unrelated queries still recall nothing instead of noise.
			if !socialRecall || recentDyadSlots == 0 || event.AudienceScope != store.AudienceDyadPrivate || event.ConversationID == query.Viewer.ConversationID {
				continue
			}
			recentDyadSlots--
			score = 0.05
		}
		out = append(out, RecallItem{
			SourceEventID: event.ID,
			TurnID:        event.TurnID,
			Text:          event.Content,
			OccurredAt:    event.OccurredAt,
			TimePrecision: event.TimePrecision,
			AudienceScope: event.AudienceScope,
			Score:         score,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		if !out[i].OccurredAt.Equal(out[j].OccurredAt) {
			return out[i].OccurredAt.After(out[j].OccurredAt)
		}
		return out[i].SourceEventID < out[j].SourceEventID
	})
	if len(out) > query.Limit {
		out = out[:query.Limit]
	}
	return out, nil
}

// lexicalTerms extracts English-like words and CJK bigrams. The goal is not
// linguistic perfection; it is a stable, inspectable recall signal that works
// for Chinese and English without an external service.
func lexicalTerms(text string) []string {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		return nil
	}
	seen := map[string]bool{}
	out := []string{}
	var word strings.Builder
	var cjk []rune
	flushWord := func() {
		if word.Len() == 0 {
			return
		}
		term := word.String()
		word.Reset()
		if !seen[term] {
			seen[term] = true
			out = append(out, term)
		}
	}
	flushCJK := func() {
		if len(cjk) == 0 {
			return
		}
		if len(cjk) == 1 {
			term := string(cjk[0])
			if !seen[term] {
				seen[term] = true
				out = append(out, term)
			}
		}
		for i := 0; i+1 < len(cjk); i++ {
			term := string(cjk[i : i+2])
			if !seen[term] {
				seen[term] = true
				out = append(out, term)
			}
		}
		cjk = nil
	}
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r):
			flushWord()
			cjk = append(cjk, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_':
			flushCJK()
			word.WriteRune(r)
		default:
			flushWord()
			flushCJK()
		}
	}
	flushWord()
	flushCJK()
	return out
}

func episodicSocialRecallQuery(text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		return false
	}
	for _, marker := range []string{"我是谁", "你是谁", "名字", "记得", "昨天", "之前", "刚才", "上次", "说过", "聊过", "认识", "关系", "who am i", "remember", "what did i say"} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func lexicalScore(terms []string, content string) float64 {
	if len(terms) == 0 {
		return 1
	}
	content = strings.ToLower(content)
	if strings.TrimSpace(content) == "" {
		return 0
	}
	hits := 0
	for _, term := range terms {
		if term == "" {
			continue
		}
		if strings.Contains(content, term) || utf8.RuneCountInString(term) == 1 && strings.ContainsRune(content, []rune(term)[0]) {
			hits++
		}
	}
	return float64(hits) / float64(len(terms))
}
