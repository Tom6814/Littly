package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

// ---------------------------------------------------------------------------
// Clock
// ---------------------------------------------------------------------------

// Clock is the single injectable wall-clock source for every time-sensitive
// path in the service. It exists so that time-dependent behaviour (interval
// measurement, timezone rendering, summary coverage) can be exercised
// deterministically instead of being read from the host clock at random call
// sites.
//
// Implementations must return an absolute instant. The rendering zone is
// applied separately, so a clock must never bake a location into its value.
type Clock interface {
	// Now returns the current instant.
	Now() time.Time
}

// SystemClock reads the host wall clock.
type SystemClock struct{}

// Now returns the current host instant in UTC.
func (SystemClock) Now() time.Time { return time.Now().UTC() }

// FixedClock is a deterministic clock used by tests and by replay tooling.
type FixedClock struct{ T time.Time }

// Now returns the fixed instant, normalized to UTC.
func (c FixedClock) Now() time.Time { return c.T.UTC() }

// ---------------------------------------------------------------------------
// Interval model
// ---------------------------------------------------------------------------

// IntervalState classifies a measured span between two instants.
type IntervalState string

const (
	// IntervalUnknown means no usable baseline exists. The span is not
	// reported at all rather than guessed at.
	IntervalUnknown IntervalState = "unknown"
	// IntervalNormal means the baseline is at or before the reference instant.
	IntervalNormal IntervalState = "normal"
	// IntervalBackwards means the baseline is after the reference instant:
	// the wall clock moved backwards, or the source carried a future
	// timestamp. A backwards span never produces a negative duration.
	IntervalBackwards IntervalState = "backwards"
)

// Elapsed is one measured span together with the state that qualifies it.
// A backwards or unknown span carries no negative duration.
type Elapsed struct {
	State IntervalState
	Span  time.Duration
	Since time.Time
}

// measureSpan measures the span from since to now.
//
// The state carries the anomaly instead of the number: a backwards clock is
// never reported as a negative interval and never as "just now".
func measureSpan(now, since time.Time) Elapsed {
	if since.IsZero() {
		return Elapsed{State: IntervalUnknown}
	}
	d := now.Sub(since)
	if d < 0 {
		return Elapsed{State: IntervalBackwards, Span: 0, Since: since}
	}
	return Elapsed{State: IntervalNormal, Span: d, Since: since}
}

// formatSpan renders a duration as a compact Chinese phrase. It is used for
// "how long ago" statements, so it stays coarse and never invents precision.
func formatSpan(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	sec := int(d.Seconds())
	switch {
	case sec < 45:
		return fmt.Sprintf("%d 秒", sec)
	case sec < 90:
		return "1 分钟"
	}
	min := int(d.Minutes())
	if min < 60 {
		return fmt.Sprintf("%d 分钟", min)
	}
	hours := min / 60
	if hours < 24 {
		if rem := min % 60; rem >= 10 {
			return fmt.Sprintf("%d 小时 %d 分钟", hours, rem)
		}
		return fmt.Sprintf("%d 小时", hours)
	}
	days := hours / 24
	if days < 7 {
		return fmt.Sprintf("%d 天", days)
	}
	if days < 30 {
		weeks, rem := days/7, days%7
		if rem > 0 {
			return fmt.Sprintf("%d 周 %d 天", weeks, rem)
		}
		return fmt.Sprintf("%d 周", weeks)
	}
	if days < 365 {
		months, rem := days/30, days%30
		if rem >= 7 {
			return fmt.Sprintf("%d 个月 %d 天", months, rem)
		}
		return fmt.Sprintf("%d 个月", months)
	}
	years, rem := days/365, (days%365)/30
	if rem > 0 {
		return fmt.Sprintf("%d 年 %d 个月", years, rem)
	}
	return fmt.Sprintf("%d 年", years)
}

// renderElapsed renders a measured span for the prompt.
//
// An unknown baseline and a backwards clock are stated as such. Neither is
// rewritten as "just now" and neither produces a negative number.
func renderElapsed(e Elapsed) string {
	switch e.State {
	case IntervalUnknown:
		return "未知（没有可用的历史记录）"
	case IntervalBackwards:
		return "无法确定（记录里的时间比当前时钟还晚）"
	default:
		return formatSpan(e.Span)
	}
}

// ---------------------------------------------------------------------------
// Message origin and instant
// ---------------------------------------------------------------------------

// messageOrigin classifies a stored message.
//
// Legacy rows carry no origin. A user-authored inbound message is treated as
// a human input; every other legacy row is treated as system output. The
// classification is a compatibility rule, not an inference about the past.
func messageOrigin(m store.Message) string {
	origin := store.NormalizeMessageOrigin(m.Origin)
	if m.Origin != "" {
		return origin
	}
	if m.Role == "user" && m.Direction == "inbound" {
		return store.MessageOriginHuman
	}
	return store.MessageOriginSynthetic
}

// isHumanMessage reports whether a message counts as a real human input.
//
// Only human-origin messages may advance a human baseline. Background tasks,
// model turns, whispers and automatic deliveries never do.
func isHumanMessage(m store.Message) bool {
	return messageOrigin(m) == store.MessageOriginHuman
}

// messageInstant returns the instant a message is anchored to.
//
// For imported history the record time is not the occurrence time, so only
// OccurredAt counts. For every other origin the record time is the best
// available instant. The second return value is false when the occurrence
// time is genuinely unknown, which keeps an unknown baseline unknown instead
// of silently borrowing the import time.
func messageInstant(m store.Message) (time.Time, bool) {
	if m.OccurredAt != nil && !m.OccurredAt.IsZero() {
		return m.OccurredAt.UTC(), true
	}
	if m.Origin == store.MessageOriginImported {
		return time.Time{}, false
	}
	if m.At.IsZero() {
		return time.Time{}, false
	}
	return m.At.UTC(), true
}

// messagePrecision returns the effective precision of a message instant.
func messagePrecision(m store.Message) string {
	if m.TimePrecision != "" {
		return m.TimePrecision
	}
	if m.Origin == store.MessageOriginImported {
		return store.PrecisionUnknown
	}
	if m.OccurredAt != nil {
		return store.PrecisionMinute
	}
	// A legacy row has no recorded precision. Claiming minutes is the
	// weakest claim that still supports a same-day reading.
	return store.PrecisionMinute
}

// ---------------------------------------------------------------------------
// Human activity baselines
// ---------------------------------------------------------------------------

// HumanActivity holds the human-exchange baselines for one turn.
//
// Every baseline is measured from the message log. None of them is read from
// a counter that the current inbound itself advances, so a baseline captured
// after the write can never collapse to a zero interval.
type HumanActivity struct {
	// Conversation is the last human message in the current conversation,
	// whoever sent it. In a group this is the group's own activity.
	Conversation Elapsed
	// Speaker is the last human message by the current speaker in the
	// current conversation. In a group this is per speaker, so another
	// member's activity never stands in for this person's time.
	Speaker Elapsed
	// OtherChannel is the last human message by the same identity in a
	// different private channel. It is only meaningful for a bound identity.
	OtherChannel Elapsed
	// OtherChannelName is the channel the other-channel baseline came from.
	OtherChannelName string
	// Bound reports whether the identity resolves to a known person.
	Bound bool
	// ConversationIsGroup reports whether the current conversation is a group.
	ConversationIsGroup bool
}

// captureHumanActivity scans the stored message log for real human inputs.
//
// The scan runs over messages, never over Person.LastInteractionAt or
// Person.LastHumanInteractionAt: those are updated by the current inbound,
// so reading them after the write would report "0 seconds since we last
// spoke". excludeID names the current message so a baseline can also be
// captured after the write without counting the current turn.
func (s *Service) captureHumanActivity(personID, conversationID, channel string, excludeID string) HumanActivity {
	st := s.st.Snapshot()
	group := s.archivedConversationIsGroup(personID, conversationID)
	activity := HumanActivity{ConversationIsGroup: group, Bound: personID != ""}
	if personID != "" {
		if _, ok := st.GetPerson(personID); ok {
			activity.Bound = true
		}
	}
	// The scan runs over the source archive, newest first, so the baselines
	// are the most recent real human inputs.
	for _, m := range s.archiveMessages(store.ArchiveQuery{Limit: 500}) {
		if m.ID == excludeID || m.ID == "" {
			continue
		}
		if !isHumanMessage(m) {
			continue
		}
		instant, known := messageInstant(m)
		if !known {
			// An import without a known occurrence time cannot anchor a gap.
			continue
		}
		if m.ConversationID == conversationID {
			// "Not captured yet" is a zero Since, not the unknown state: a fresh
			// Elapsed has an empty State, so comparing against IntervalUnknown
			// here silently kept every baseline empty and made every gap read as
			// unknown.
			if activity.Conversation.Since.IsZero() {
				activity.Conversation = Elapsed{State: IntervalNormal, Since: instant}
			}
			if personID != "" && m.PeopleID == personID && activity.Speaker.Since.IsZero() {
				activity.Speaker = Elapsed{State: IntervalNormal, Since: instant}
			}
			continue
		}
		// Another conversation. Only a private exchange by the same identity
		// counts, and a group never stands in for a private channel.
		if personID == "" || m.PeopleID != personID {
			continue
		}
		if s.archivedConversationIsGroup(m.PeopleID, m.ConversationID) {
			continue
		}
		if activity.OtherChannel.Since.IsZero() {
			activity.OtherChannel = Elapsed{State: IntervalNormal, Since: instant}
			activity.OtherChannelName = m.Channel
		}
	}
	return activity
}

// measureHumanActivity converts the captured baselines into measured spans
// against the reference instant.
func measureHumanActivity(activity HumanActivity, now time.Time) HumanActivity {
	activity.Conversation = measureSpan(now, activity.Conversation.Since)
	activity.Speaker = measureSpan(now, activity.Speaker.Since)
	activity.OtherChannel = measureSpan(now, activity.OtherChannel.Since)
	return activity
}

// ---------------------------------------------------------------------------
// Background activity
// ---------------------------------------------------------------------------

// BackgroundActivity records her own background work separately from human
// contact. A heartbeat, a dream, a whisper or a tool round never advances the
// human baseline.
type BackgroundActivity struct {
	LastHeartbeatAt *time.Time
	LastDreamAt     *time.Time
	LastWhisperAt   *time.Time
	LastToolAt      *time.Time
}

// captureBackgroundActivity reads the background timestamps from runtime state.
func (s *Service) captureBackgroundActivity() BackgroundActivity {
	st := s.st.Snapshot()
	return BackgroundActivity{
		LastHeartbeatAt: st.Runtime.LastHeartbeatAt,
		LastDreamAt:     st.Runtime.LastDreamAt,
		LastWhisperAt:   st.Runtime.LastWhisperAt,
		LastToolAt:      st.Runtime.LastToolActivityAt,
	}
}

// ---------------------------------------------------------------------------
// Turn time context
// ---------------------------------------------------------------------------

// TurnTimeContext is the time metadata of one turn.
//
// It separates the current instant, the arrival time of the message being
// answered, the human-exchange baselines, and her own background activity.
// Each field is measured independently; none of them substitutes for another.
type TurnTimeContext struct {
	// PreparedAt is the instant the request was prepared.
	PreparedAt time.Time
	// ReceivedAt is when the current inbound message arrived.
	ReceivedAt time.Time
	// ReceivedKnown is false when the source did not report an arrival time.
	ReceivedKnown bool
	// Origin classifies the current inbound.
	Origin string
	// Zone is the zone the human timeline is rendered in.
	Zone string
	// AgentZone is her own configured zone.
	AgentZone string
	// ClientZone is the zone the client reported for this request, if any.
	ClientZone string
	// ServerZone is the host's own zone.
	ServerZone string
	// Human holds the human-exchange baselines.
	Human HumanActivity
	// Background holds her own background activity timestamps.
	Background BackgroundActivity
	// Group reports whether the current conversation is a group.
	Group bool
}

// renderZone returns the location used for rendering this context.
func (t TurnTimeContext) renderZone() *time.Location {
	if t.Zone != "" {
		if loc, err := time.LoadLocation(t.Zone); err == nil {
			return loc
		}
	}
	if t.AgentZone != "" {
		if loc, err := time.LoadLocation(t.AgentZone); err == nil {
			return loc
		}
	}
	return time.UTC
}

// render produces the time-context block for the system prompt.
//
// The block is system metadata. It states facts about the message log and the
// clock; it never suggests how the conversation should feel about them.
func (t TurnTimeContext) render() string {
	loc := t.renderZone()
	now := t.PreparedAt.In(loc)
	var b strings.Builder
	b.WriteString("<time_context>\n")
	b.WriteString("系统提供的时间事实，用来理解对话的时序。它不是对方说的话：不要复述给对方，不要写进碎念或记忆，也不要拿它当成新的事情。\n")
	fmt.Fprintf(&b, "现在：%s（%s）\n", now.Format("2006-01-02 15:04:05 Monday"), zoneLabel(t.Zone, loc))
	if t.ReceivedKnown {
		fmt.Fprintf(&b, "这条消息到达：%s\n", t.ReceivedAt.In(loc).Format("2006-01-02 15:04:05"))
	} else {
		b.WriteString("这条消息到达：未知（系统没有报告到达时间）\n")
	}
	fmt.Fprintf(&b, "这条消息是：%s\n", originLabel(t.Origin))
	if t.ClientZone != "" && t.ClientZone != t.Zone {
		fmt.Fprintf(&b, "客户端报告的时区：%s\n", t.ClientZone)
	}
	if t.AgentZone != "" && t.AgentZone != t.Zone {
		fmt.Fprintf(&b, "你的时区：%s\n", t.AgentZone)
	}
	switch {
	case t.Group:
		b.WriteString("这是群聊：这个会话里的时间属于这个会话，你自己发言的时间只算你自己。\n")
		fmt.Fprintf(&b, "这个会话里最后一次有人发言：%s\n", renderElapsed(t.Human.Conversation))
		if t.Human.Speaker.State != IntervalUnknown {
			fmt.Fprintf(&b, "这个人自己上一次在这个群里发言：%s\n", renderElapsed(t.Human.Speaker))
		}
	default:
		fmt.Fprintf(&b, "这条渠道上上一次有人跟你说话：%s\n", renderElapsed(t.Human.Conversation))
	}
	if t.Human.OtherChannel.State != IntervalUnknown {
		name := t.Human.OtherChannelName
		if name == "" {
			name = "别的私聊渠道"
		}
		fmt.Fprintf(&b, "同一个人的另一个私聊渠道（%s）上一次说话：%s\n", name, renderElapsed(t.Human.OtherChannel))
	} else if t.Human.Bound && !t.Group {
		b.WriteString("同一个人的其他私聊渠道：没有记录\n")
	}
	b.WriteString("对方现在说的话里的相对日期以现在为准；你引用旧消息时，那句话里的相对日期以它当时为准。\n")
	b.WriteString("对方多久没说话只是记录里的事实，可能只是忙、可能在别处。它不等于对方冷落你，不用来降低关系，也不用来抱怨或演委屈。\n")
	b.WriteString("</time_context>")
	return b.String()
}

// zoneLabel renders a zone with a readable fallback.
func zoneLabel(name string, loc *time.Location) string {
	if name != "" {
		return name
	}
	return loc.String()
}

// originLabel renders a message origin for the prompt.
func originLabel(origin string) string {
	switch origin {
	case store.MessageOriginHuman:
		return "真人输入"
	case store.MessageOriginImported:
		return "导入的历史"
	case store.MessageOriginSynthetic:
		return "系统合成"
	case store.MessageOriginAuto:
		return "自动投递"
	case store.MessageOriginBackground:
		return "后台任务"
	default:
		return "未知渠道"
	}
}

// ---------------------------------------------------------------------------
// Builders
// ---------------------------------------------------------------------------

// TimeContextInput describes one inbound turn that needs a time context.
type TimeContextInput struct {
	// PersonID is the identity the message belongs to.
	PersonID string
	// ConversationID is the conversation the message belongs to.
	ConversationID string
	// Channel is the source channel.
	Channel string
	// ConversationType is private|group|thread.
	ConversationType string
	// MessageID is the current inbound message, excluded from the baselines.
	MessageID string
	// ReceivedAt is the arrival instant reported by the source.
	ReceivedAt time.Time
	// ReceivedKnown reports whether the source reported an arrival time.
	ReceivedKnown bool
	// Origin classifies the current inbound.
	Origin string
	// ClientZone is the zone the client reported for this request.
	ClientZone string
}

// buildTurnTimeContext assembles the time metadata for one turn.
//
// now is the request-preparation instant and is read from the injected clock.
// The human baselines are captured from the message log and never from a
// counter the current inbound advances.
func (s *Service) buildTurnTimeContext(in TimeContextInput) TurnTimeContext {
	now := s.Now()
	activity := s.captureHumanActivity(in.PersonID, in.ConversationID, in.Channel, in.MessageID)
	activity = measureHumanActivity(activity, now)
	agentZone := s.Person().Timezone
	if agentZone == "" {
		agentZone = "UTC"
	}
	zone := s.timeZoneFor(in, agentZone)
	tc := TurnTimeContext{
		PreparedAt:    now,
		ReceivedAt:    in.ReceivedAt,
		ReceivedKnown: in.ReceivedKnown,
		Origin:        in.Origin,
		Zone:          zone,
		AgentZone:     agentZone,
		ClientZone:    in.ClientZone,
		ServerZone:    time.Local.String(),
		Human:         activity,
		Background:    s.captureBackgroundActivity(),
		Group:         activity.ConversationIsGroup,
	}
	if !tc.ReceivedKnown {
		tc.ReceivedAt = now
	}
	return tc
}

// timeZoneFor chooses the zone used to render the human timeline.
//
// The order is deliberate: an explicitly reported client zone wins, then an
// explicitly configured zone for that identity, and finally her own zone.
// Nothing is inferred from IP, language or the data centre.
func (s *Service) timeZoneFor(in TimeContextInput, agentZone string) string {
	if in.ClientZone != "" {
		if _, err := time.LoadLocation(in.ClientZone); err == nil {
			return in.ClientZone
		}
	}
	if in.PersonID != "" {
		if p, ok := s.st.GetPerson(in.PersonID); ok && p.TimezoneExplicit && p.Timezone != "" {
			if _, err := time.LoadLocation(p.Timezone); err == nil {
				return p.Timezone
			}
		}
	}
	return agentZone
}

// ---------------------------------------------------------------------------
// Clock access on the service
// ---------------------------------------------------------------------------

// Now returns the current instant from the injected clock.
func (s *Service) Now() time.Time {
	s.clockMu.RLock()
	clock := s.clock
	s.clockMu.RUnlock()
	if clock == nil {
		return time.Now().UTC()
	}
	return clock.Now().UTC()
}

// SetClock replaces the service clock. It is intended for tests, deterministic
// replay and hosts that own their own time source.
func (s *Service) SetClock(clock Clock) {
	s.clockMu.Lock()
	if clock == nil {
		clock = SystemClock{}
	}
	s.clock = clock
	s.clockMu.Unlock()
}

// ---------------------------------------------------------------------------
// Prompt integration
// ---------------------------------------------------------------------------

// timeContextRefreshInterval is the minimum gap between two clock refreshes
// inside one turn. A tool round that finishes quickly does not need a new
// reading; a slow one does.
const timeContextRefreshInterval = 2 * time.Minute

// timeContextOpen and timeContextClose mark the time block in the system
// prompt. They are structural, so reference material can never fake one.
const (
	timeContextOpen  = "<time_context>"
	timeContextClose = "</time_context>"
)

// replaceTimeBlock swaps the time block inside a prompt.
//
// The block is located by its closing tag and then by the last opening tag
// before it, so a stray mention of the tag name in prose cannot make the
// replacement land in the wrong place. When the prompt has no time block the
// block is appended, so a caller can never silently lose the time metadata.
func replaceTimeBlock(content, block string) string {
	end := strings.LastIndex(content, timeContextClose)
	if end < 0 {
		return content + "\n" + block
	}
	start := strings.LastIndex(content[:end], timeContextOpen)
	if start < 0 {
		return content + "\n" + block
	}
	return content[:start] + block + content[end+len(timeContextClose):]
}

// timeContextRefresher returns a callback that re-renders the time block for
// a later step of the same turn.
//
// Only the current clock moves. The human baselines stay exactly as they were
// measured when the turn started, so a long tool round refreshes "now" without
// re-baselining "since the last human message".
func (s *Service) timeContextRefresher(tc TurnTimeContext) func() (string, bool) {
	return func() (string, bool) {
		now := s.Now()
		refreshed := tc
		refreshed.PreparedAt = now
		// The measured spans are re-derived from the same baseline instants so
		// the wording stays consistent with the new clock, but no baseline
		// is looked up again.
		refreshed.Human = measureHumanActivity(tc.Human, now)
		block := refreshed.render()
		if !strings.Contains(block, timeContextOpen) {
			return "", false
		}
		return block, true
	}
}

// HumanContact is the most recent real human message across every channel.
//
// It answers "has anyone talked to her at all", which is a different question
// from "has the owner messaged in the web chat". Reporting the second as the
// first made a heartbeat describe a three-week silence while someone had written
// that morning on another channel.
type HumanContact struct {
	Since          time.Time
	PersonID       string
	Channel        string
	ConversationID string
	Known          bool
}

// MostRecentHumanContact scans the source archive for the newest message a real
// person wrote to her, on any channel.
func (s *Service) MostRecentHumanContact(excludeID string) HumanContact {
	out := HumanContact{}
	for _, m := range s.archiveMessages(store.ArchiveQuery{Limit: 500}) {
		if m.ID == "" || m.ID == excludeID || !isHumanMessage(m) {
			continue
		}
		instant, known := messageInstant(m)
		if !known {
			continue
		}
		if out.Known && !instant.After(out.Since) {
			continue
		}
		out = HumanContact{
			Since: instant, PersonID: m.PeopleID, Channel: m.Channel,
			ConversationID: m.ConversationID, Known: true,
		}
	}
	return out
}

// elapsedFor renders the gap since an instant, or unknown when there is none.
func (s *Service) elapsedFor(since time.Time) Elapsed {
	return measureSpan(s.Now(), since)
}
