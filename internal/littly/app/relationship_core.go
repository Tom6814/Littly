package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

// The relationship core is the small block of what is true about a relationship
// right now: how she stands with this person, when they last actually spoke, and
// what she has promised them and has not done yet.
//
// It exists because those three facts were previously scattered — the tier in one
// field, the gap computed per call site, the promises only visible if she happened
// to search for them — so a reply could be written as if nothing had ever happened
// between them, or as if she had never said she would do something.
//
// It never states a maintenance priority: a position is an internal allocation and
// must not read as a rank she could say out loud.

// relationshipCore renders the block for one person. It returns "" when there is
// nothing factual to say.
func (s *Service) relationshipCore(person store.Person, tc TurnTimeContext, conversationID, channel string) string {
	var b strings.Builder

	// When they last actually spoke, measured from the source archive so a busy
	// heartbeat cannot make it look like a silence.
	conversation := measureHumanActivity(
		s.captureHumanActivity(person.ID, conversationID, channel, ""), tc.PreparedAt)
	if !conversation.Conversation.Since.IsZero() {
		fmt.Fprintf(&b, "这个会话上次说话：%s\n", renderElapsed(conversation.Conversation))
	}
	if !conversation.OtherChannel.Since.IsZero() {
		fmt.Fprintf(&b, "你们上次在%s说话：%s\n", conversation.OtherChannelName, renderElapsed(conversation.OtherChannel))
	} else if !conversation.Speaker.Since.IsZero() && conversation.Speaker.Since.Equal(conversation.Conversation.Since) {
		fmt.Fprintf(&b, "上次跟你说话：%s\n", renderElapsed(conversation.Speaker))
	}

	// What she said she would do and has not done. A promise to *this* person
	// matters most; one made elsewhere is still hers to keep.
	if promises := s.pendingPromisesFor(person.ID, tc.PreparedAt); len(promises) > 0 {
		b.WriteString("还没做的约定：\n")
		for _, line := range promises {
			b.WriteString("- " + sanitizeWorldbookText(line) + "\n")
		}
	}
	return b.String()
}

// pendingPromisesFor lists the appointments she has made that are still open.
//
// A promise whose time nobody knows is included with an explicit note, because
// "I said I would call and never picked a time" is a real open promise.
func (s *Service) pendingPromisesFor(personID string, now time.Time) []string {
	st := s.st.Snapshot()
	doc, err := readConsole(&st)
	if err != nil {
		return nil
	}
	out := []string{}
	for _, row := range doc.Schedules {
		if row.Status != "" && row.Status != "pending" {
			continue
		}
		if row.FireAt.IsZero() {
			continue
		}
		when := row.FireAt.In(s.historyLocation(nil)).Format("01-02 15:04")
		if row.FireAt.Before(now) {
			out = append(out, fmt.Sprintf("%s 该做但还没做：%s", when, truncate(row.Prompt, 60)))
			continue
		}
		out = append(out, fmt.Sprintf("%s 要做：%s", when, truncate(row.Prompt, 60)))
	}
	// Promises from a phone call that never got a time.
	for _, entry := range doc.CallPromises {
		if owner, _ := entry["personId"].(string); owner != "" && owner != personID {
			continue
		}
		if what, _ := entry["what"].(string); strings.TrimSpace(what) != "" {
			out = append(out, "说好要做但没定时间："+truncate(what, 60))
		}
	}
	// A long list is noise; the nearest few are what she needs to act on.
	if len(out) > 5 {
		out = out[:5]
	}
	return out
}
