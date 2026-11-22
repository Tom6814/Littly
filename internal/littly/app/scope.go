package app

import (
	"strings"

	"github.com/felinics/memoh/internal/littly/store"
)

// AgentSelfID names the agent in internal thinking. It is deliberately not a
// store.Person: the single persona owns the memory, while "owner" is the human
// contact whose memories have a relationship scope.
const AgentSelfID = "self"

// OwnerID is the real owner contact. It must never be used as a stand-in for
// the agent's own identity.
const OwnerID = "owner"

// TurnScope is the complete identity/permission context of one model turn.
// Permissions are enforced from this value, never from prose in the prompt.
type TurnScope struct {
	ActorID          string // author of the current message / action initiator
	AudienceID       string // current conversation partner; "" for group/unknown
	Channel          string
	ConversationID   string
	ConversationType string // private|group|thread|web|internal
	Internal         bool   // heartbeat / dream internal thinking
	PrivateUsed      bool   // set when internal tools exposed private material

	// TurnID names the turn this scope belongs to. ToolCallID names the
	// individual call inside it. Together they form the request idempotency
	// key, so a replayed call returns its first receipt instead of writing a
	// second record.
	TurnID     string
	ToolCallID string
}

// requestKey is the idempotency key of one tool call. It is empty when the
// scope has no turn identity, in which case the caller keeps no replay guard
// rather than inventing a key that could collide with another turn.
func (s TurnScope) requestKey(tool string) string {
	if s.TurnID == "" {
		return ""
	}
	return "tool:" + tool + ":" + s.TurnID + ":" + s.ToolCallID
}

func (s TurnScope) IsGroup() bool {
	return strings.EqualFold(s.ConversationType, "group") ||
		strings.HasPrefix(s.ConversationID, "group:") ||
		strings.Contains(s.ConversationID, ":group:")
}

// Viewer is the memory ACL identity. Internal thinking can read private
// memories; external generation can only read public plus the current person's
// relationship memories.
type Viewer struct {
	Kind     string // self|person|unknown
	PersonID string
	Internal bool
}

func (s TurnScope) Viewer() Viewer {
	if s.Internal {
		return Viewer{Kind: "self", Internal: true}
	}
	if s.IsGroup() || strings.TrimSpace(s.AudienceID) == "" {
		return Viewer{Kind: "unknown"}
	}
	return Viewer{Kind: "person", PersonID: s.AudienceID}
}

func (v Viewer) Allows(m store.Memory) bool {
	if !memoryActive(m) {
		return false
	}
	switch m.Visibility {
	case "public":
		return true
	case "private":
		return v.Internal
	case "relationship":
		if v.Internal {
			return true
		}
		return v.PersonID != "" && m.VisibilityPeopleID == v.PersonID
	default:
		return false
	}
}

func memoryActive(m store.Memory) bool {
	status := strings.TrimSpace(m.Status)
	return status == "" || status == "active"
}

// scopeForChat builds an external generation scope. A group is never allowed
// to unlock a relationship scope merely because a known person is present.
// TurnContext is the single description of one turn: who is speaking, to which
// audience, on which conversation, and what the clock looked like when the
// message arrived.
//
// It is built once, at the entry point, and carried as one value. The previous
// shape passed TurnScope and TurnTimeContext separately, which allowed a prompt
// to be assembled with a scope from this turn and a time context invented from a
// different one — and that is exactly the bug the reply decision had.
type TurnContext struct {
	Scope TurnScope
	Time  TurnTimeContext
}

// PromptForTurn is the only prompt assembler for a turn. Callers that do not have
// a real turn must use PreviewContext, whose name says the time is not a real
// arrival.
func (s *Service) PromptForTurn(tc TurnContext, memories []store.Memory, query, recent string) string {
	return s.assembleTurnPrompt(tc, memories, query, recent)
}

// PreviewContext builds a context for a debug or preview prompt.
//
// It is not a turn: nothing arrived, so the arrival instant is "now" and the
// human baselines are whatever the archive holds. It exists so that console and
// test callers do not quietly reach for the turn path, and so that the fake is
// visible at the call site.
func (s *Service) PreviewContext(scope TurnScope) TurnContext {
	return TurnContext{Scope: scope, Time: s.buildTurnTimeContext(TimeContextInput{
		PersonID:         scope.AudienceID,
		ConversationID:   scope.ConversationID,
		Channel:          scope.Channel,
		ConversationType: scope.ConversationType,
		ReceivedAt:       s.Now(),
		ReceivedKnown:    true,
		Origin:           store.MessageOriginHuman,
	})}
}

func scopeForChat(actorID, audienceID, channel, conversationID, conversationType string) TurnScope {
	return TurnScope{
		ActorID: actorID, AudienceID: audienceID, Channel: channel,
		ConversationID: conversationID, ConversationType: conversationType,
	}
}
