package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
)

type ChatResult struct {
	Reply       string     `json:"reply"`
	Replied     bool       `json:"replied"`
	Action      string     `json:"action"`
	Reason      string     `json:"reason"`
	ScheduledAt *time.Time `json:"scheduled_at,omitempty"`
	// TurnID identifies the turn this answer belongs to. The caller uses it
	// to record whether the platform actually delivered the reply.
	TurnID string `json:"turn_id,omitempty"`
}

// ChatOptions carries the metadata a channel adapter knows about one
// inbound message but the core service cannot infer.
type ChatOptions struct {
	// ReceivedAt is the arrival instant the source reported.
	ReceivedAt time.Time
	// ReceivedKnown reports whether the source reported an arrival time.
	ReceivedKnown bool
	// Origin classifies the source of the message.
	Origin string
	// OriginTimezone is the IANA zone the source reported.
	OriginTimezone string
	// TimePrecision states how exact the arrival instant is.
	TimePrecision string
	// ClientZone is the zone the client reported for this request.
	ClientZone string
	// Images are data URLs attached to this inbound message.
	//
	// They are sent to the model as image parts on the current turn only. They
	// are deliberately not archived: a photo the person shared in a chat is not
	// a memory she may resurrect and redisplay later, and storing it would make
	// that possible.
	Images []string
}

// chatOptionsFrom derives the chat options for a source that reports nothing
// beyond the text: a live web input typed by a person right now.
func chatOptionsFrom(origin string) ChatOptions {
	return ChatOptions{ReceivedKnown: true, Origin: origin, TimePrecision: store.PrecisionExact}
}

func (s *Service) HandleChat(ctx context.Context, content string) (ChatResult, error) {
	return s.HandleChatWithOptions(ctx, content, chatOptionsFrom(store.MessageOriginHuman))
}

// HandleChatWithOptions answers an inbound message that carries source
// metadata such as the arrival instant and the reporting time zone.
// visionEnabled reports whether the configured model can be given images.
func (s *Service) visionEnabled() bool {
	return s.Config().Brain.Vision
}

// rejectUnreadableImages fails loudly when a picture is attached to a model that
// cannot read it. Dropping it silently would make her answer as if it were never
// sent, which is the worst outcome: the person believes it was seen.
func (s *Service) rejectUnreadableImages(images []string) error {
	if len(images) == 0 {
		return nil
	}
	if s.visionEnabled() {
		return nil
	}
	return fmt.Errorf("当前模型不支持读图：请在模型设置里选择支持读图的模型并打开「支持读图」")
}

func (s *Service) HandleChatWithOptions(ctx context.Context, content string, opts ChatOptions) (ChatResult, error) {
	s.chatMu.Lock()
	defer s.chatMu.Unlock()
	s.resumeOnInbound()
	if err := s.ClearBusinessMedia(ctx, "web:owner"); err != nil {
		return ChatResult{}, err
	}
	content = strings.TrimSpace(content)
	if content == "" && len(opts.Images) == 0 {
		return ChatResult{}, fmt.Errorf("empty message")
	}
	if err := s.rejectUnreadableImages(opts.Images); err != nil {
		return ChatResult{}, err
	}
	owner := s.Person()
	cfg := s.Config()
	convID := "web:owner"
	now := s.Now()
	if opts.Origin == "" {
		opts.Origin = store.MessageOriginHuman
	}
	if !opts.ReceivedKnown {
		opts.ReceivedAt = now
	} else {
		opts.ReceivedAt = opts.ReceivedAt.UTC()
	}
	if opts.TimePrecision == "" {
		opts.TimePrecision = store.PrecisionExact
	}
	// The human baselines are captured before this inbound is written and
	// before the interaction counter moves, so the measured gap can never
	// collapse to the moment this turn started.
	timeCtx := s.buildTurnTimeContext(TimeContextInput{
		PersonID:         owner.ID,
		ConversationID:   convID,
		Channel:          "web",
		ConversationType: "private",
		ReceivedAt:       opts.ReceivedAt,
		ReceivedKnown:    opts.ReceivedKnown,
		Origin:           opts.Origin,
		ClientZone:       opts.ClientZone,
	})
	// The request event and the turn it opens are written together. If the
	// process stops during generation, the turn stays visible as processing
	// instead of leaving a human message that looks like it was answered.
	handle, err := s.BeginTurn(ctx, TurnInput{
		PersonID:         OwnerID,
		ConversationID:   convID,
		ConversationType: "private",
		Channel:          "web",
		ActorID:          owner.ID,
		AudienceID:       owner.ID,
		Role:             "user",
		Kind:             store.EventKindMessage,
		Content:          content,
		Payload: map[string]any{
			"origin":          opts.Origin,
			"origin_timezone": opts.OriginTimezone,
		},
		OccurredAt:    opts.ReceivedAt,
		OccurredKnown: opts.ReceivedKnown,
		TimePrecision: opts.TimePrecision,
	})
	if err != nil {
		return ChatResult{}, err
	}
	var touchErr error
	owner, touchErr = s.TouchInteraction(owner.ID, opts.Origin)
	if touchErr != nil {
		return ChatResult{}, touchErr
	}
	decision := s.DecideReply(ctx, owner, content, timeCtx)
	decisionID := store.NewID("rd")
	if err := s.st.Mutate(func(st *store.State) error {
		st.ReplyDecisions = append(st.ReplyDecisions, store.ReplyDecision{
			ID: decisionID, PeopleID: owner.ID, Channel: "web", InboundRef: handle.RequestEventID, ReceivedAt: now,
			Factors: map[string]any{"traits": cfg.Person.Traits, "action": decision.Action, "delay": decision.DelaySeconds},
			Action:  decision.Action, Reason: decision.Reason, DecidedAt: s.Now(),
		})
		return nil
	}); err != nil {
		return ChatResult{}, err
	}
	if decision.Action == "no_reply" {
		if err := s.NoReplyTurn(ctx, handle, decision.Reason); err != nil {
			return ChatResult{}, err
		}
		if err := s.st.Mutate(func(st *store.State) error {
			st.Runtime.Mood = clamp(st.Runtime.Mood-1, 0, 100)
			s.st.AppendEvent(st, "reply", "没有回消息", decision.Reason, owner.ID, "")
			return nil
		}); err != nil {
			return ChatResult{}, err
		}
		return ChatResult{Replied: false, Action: decision.Action, Reason: decision.Reason, TurnID: handle.TurnID}, nil
	}
	scope := scopeForChat(owner.ID, owner.ID, "web", convID, "private")
	scope.TurnID = handle.TurnID
	reply, err := s.generateReply(ctx, owner, scope, content, handle.RequestEventID, timeCtx, opts.Images)
	if err != nil {
		// The turn failed: no answer exists and none is invented.
		if failErr := s.FailTurn(ctx, handle, store.FailureModel, err); failErr != nil {
			return ChatResult{}, failErr
		}
		return ChatResult{}, err
	}
	due := now
	var scheduled *time.Time
	if decision.Action == "later" || decision.Action == "explain_later" {
		d := decision.DelaySeconds
		if d <= 0 {
			d = 600
		}
		due = now.Add(time.Duration(d) * time.Second)
		scheduled = &due
	}
	if scheduled != nil {
		if err := s.st.Mutate(func(st *store.State) error {
			st.Outbox = append(st.Outbox, store.Outbox{ID: store.NewID("ob"), Kind: "reply", Channel: "web", PeopleID: owner.ID, ConversationRef: convID, DecisionID: decisionID, DueAt: due, Status: "queued", Payload: reply, RefType: "turn", RefID: handle.TurnID, CreatedAt: now, UpdatedAt: now})
			s.st.AppendEvent(st, "reply", "稍后回复", decision.Reason, owner.ID, "")
			return nil
		}); err != nil {
			return ChatResult{}, err
		}
		return ChatResult{Reply: "", Replied: false, Action: decision.Action, Reason: decision.Reason, ScheduledAt: scheduled, TurnID: handle.TurnID}, nil
	}
	// The answer and the completed turn are written together. Delivery is a
	// separate fact and is recorded after the caller had the chance to send.
	if err := s.CompleteTurn(ctx, handle, TurnReply{Content: reply}); err != nil {
		return ChatResult{}, err
	}
	if err := s.st.Mutate(func(st *store.State) error {
		s.ConsumeBusinessMedia(st, convID, handle.TurnID)
		st.Runtime.Mood = clamp(st.Runtime.Mood+3, 0, 100)
		st.Runtime.SocialNeed = clamp(st.Runtime.SocialNeed-10, 0, 100)
		st.Runtime.Energy = clamp(st.Runtime.Energy-1, 0, 100)
		for i := range st.ReplyDecisions {
			if st.ReplyDecisions[i].ID == decisionID {
				sent := s.Now()
				st.ReplyDecisions[i].SentAt = &sent
				st.ReplyDecisions[i].Outcome = "sent"
			}
		}
		s.st.AppendEvent(st, "chat", "回复了消息", truncate(reply, 60), owner.ID, "")
		return nil
	}); err != nil {
		return ChatResult{}, err
	}
	// The web console renders the reply from this response, so the answer
	// reached the reader.
	if err := s.RecordDelivery(ctx, handle, store.DeliverySent, nil); err != nil {
		return ChatResult{}, err
	}
	// A long message is not a long-term fact. The source event is archived and
	// the Dream pass decides later whether it deserves a curated memory.
	return ChatResult{Reply: reply, Replied: true, Action: decision.Action, Reason: decision.Reason, TurnID: handle.TurnID}, nil
}

// generateReply produces the reply for one turn.
//
// The time context is captured by the caller before the inbound was written,
// so the prompt carries the real gap since the last human exchange.
func (s *Service) generateReply(ctx context.Context, owner store.Person, scope TurnScope, content, inboundID string, tc TurnTimeContext, images []string) (string, error) {
	if s.LLM() == nil {
		return s.fallbackReply(content), nil
	}
	memories, memoryErr := s.memoriesForScope(ctx, content, time.Time{}, time.Time{}, scope.Viewer(), s.Config().Memory.RetrievalTopK)
	if memoryErr != nil {
		return "", memoryErr
	}
	recent := s.recentConversationText(scope.AudienceID, scope.ConversationID, 4, "")
	system := s.PromptForTurn(TurnContext{Scope: scope, Time: tc}, memories, content, recent)
	history, historyErr := s.prepareHistory(ctx, owner.ID, "web:owner", inboundID, tc)
	if historyErr != nil {
		return "", historyErr
	}
	// The message being answered is the live user turn and appears exactly
	// once: the history window holds everything before it.
	messages := append([]llm.Message{{Role: llm.RoleSystem, Content: system}}, history...)
	// The image rides on the current turn only. Archive and history stay text:
	// a photo is what the person said now, not something she may replay.
	messages = append(messages, llm.Message{Role: llm.RoleUser, Content: content, ImageURLs: images})
	text, err := s.runTools(ctx, messages, s.toolSpecsForScope(scope), &scope, nil)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(text) == "" {
		return s.fallbackReply(content), nil
	}
	// History lines are rendered as "[time] text", and she copies the shape into
	// her own reply. The label is metadata, so it must not survive into what the
	// person reads.
	return strings.TrimSpace(stripLeakedTimeLabel(text)), nil
}

func (s *Service) fallbackReply(content string) string {
	if strings.Contains(content, "在吗") {
		return "在。"
	}
	if strings.Contains(content, "你好") || strings.Contains(content, "hi") {
		return "你好呀。"
	}
	return "嗯，我在想事情。"
}

// HandleChannelChat answers an inbound external-channel message as a specific
// person. Replies are returned synchronously (channel adapters send them), so
// delayed web outbox semantics are not used here.
func (s *Service) HandleChannelChat(ctx context.Context, p store.Person, convID, channelType, content string) (ChatResult, error) {
	return s.HandleChannelChatWithType(ctx, p, convID, channelType, "private", content)
}

// HandleChannelChatWithType carries the platform conversation type so a group
// can never unlock a person's relationship memories or receive whispers.
func (s *Service) HandleChannelChatWithType(ctx context.Context, p store.Person, convID, channelType, conversationType, content string) (ChatResult, error) {
	return s.HandleChannelChatWithOptions(ctx, p, convID, channelType, conversationType, content, chatOptionsFrom(store.MessageOriginHuman))
}

// HandleChannelChatWithOptions answers an inbound channel message that
// carries source metadata such as the platform arrival instant.
func (s *Service) HandleChannelChatWithOptions(ctx context.Context, p store.Person, convID, channelType, conversationType, content string, opts ChatOptions) (ChatResult, error) {
	s.chatMu.Lock()
	defer s.chatMu.Unlock()
	s.resumeOnInbound()
	if err := s.ClearBusinessMedia(ctx, convID); err != nil {
		return ChatResult{}, err
	}
	content = strings.TrimSpace(content)
	if content == "" {
		return ChatResult{}, fmt.Errorf("empty message")
	}
	now := s.Now()
	if opts.Origin == "" {
		opts.Origin = store.MessageOriginHuman
	}
	if !opts.ReceivedKnown {
		opts.ReceivedAt = now
	} else {
		opts.ReceivedAt = opts.ReceivedAt.UTC()
	}
	if opts.TimePrecision == "" {
		opts.TimePrecision = store.PrecisionMinute
	}
	// The baselines are captured before this inbound is written and before
	// the interaction counter moves.
	timeCtx := s.buildTurnTimeContext(TimeContextInput{
		PersonID:         p.ID,
		ConversationID:   convID,
		Channel:          channelType,
		ConversationType: conversationType,
		ReceivedAt:       opts.ReceivedAt,
		ReceivedKnown:    opts.ReceivedKnown,
		Origin:           opts.Origin,
	})
	handle, err := s.BeginTurn(ctx, TurnInput{
		PersonID:         OwnerID,
		ConversationID:   convID,
		ConversationType: conversationType,
		Channel:          channelType,
		ActorID:          p.ID,
		AudienceID:       p.ID,
		Role:             "user",
		Kind:             store.EventKindMessage,
		Content:          content,
		Payload: map[string]any{
			"origin":          opts.Origin,
			"origin_timezone": opts.OriginTimezone,
		},
		OccurredAt:    opts.ReceivedAt,
		OccurredKnown: opts.ReceivedKnown,
		TimePrecision: opts.TimePrecision,
	})
	if err != nil {
		return ChatResult{}, err
	}
	var touchErr error
	p, touchErr = s.TouchInteraction(p.ID, opts.Origin)
	if touchErr != nil {
		return ChatResult{}, touchErr
	}
	decision := s.DecideReply(ctx, p, content, timeCtx)
	decisionID := store.NewID("rd")
	if err := s.st.Mutate(func(st *store.State) error {
		st.ReplyDecisions = append(st.ReplyDecisions, store.ReplyDecision{ID: decisionID, PeopleID: p.ID, Channel: channelType, InboundRef: handle.RequestEventID, ReceivedAt: now, Action: decision.Action, Reason: decision.Reason, DecidedAt: s.Now(), Factors: map[string]any{"channel": channelType}})
		return nil
	}); err != nil {
		return ChatResult{}, err
	}
	if decision.Action == "no_reply" {
		if err := s.NoReplyTurn(ctx, handle, decision.Reason); err != nil {
			return ChatResult{}, err
		}
		if err := s.st.Mutate(func(st *store.State) error {
			s.st.AppendEvent(st, "reply", "没有回消息", decision.Reason, p.ID, "")
			return nil
		}); err != nil {
			return ChatResult{}, err
		}
		return ChatResult{Replied: false, Action: decision.Action, Reason: decision.Reason, TurnID: handle.TurnID}, nil
	}
	audience := p.ID
	if conversationType == "group" || conversationType == "thread" {
		audience = ""
	}
	scope := scopeForChat(p.ID, audience, channelType, convID, conversationType)
	scope.TurnID = handle.TurnID
	reply, err := s.generateReplyFor(ctx, p, scope, content, handle.RequestEventID, timeCtx, opts.Images)
	if err != nil {
		if failErr := s.FailTurn(ctx, handle, store.FailureModel, err); failErr != nil {
			return ChatResult{}, failErr
		}
		return ChatResult{}, err
	}
	if decision.Action == "later" || decision.Action == "explain_later" {
		delay := decision.DelaySeconds
		if delay <= 0 {
			delay = 600
		}
		if delay > 21600 {
			delay = 21600
		}
		due := now.Add(time.Duration(delay) * time.Second)
		if err := s.st.Mutate(func(st *store.State) error {
			st.Outbox = append(st.Outbox, store.Outbox{ID: store.NewID("ob"), Kind: "reply", Channel: channelType, PeopleID: p.ID, ConversationRef: convID, DecisionID: decisionID, DueAt: due, Status: "queued", Payload: reply, RefType: "turn", RefID: handle.TurnID, CreatedAt: now, UpdatedAt: now})
			return nil
		}); err != nil {
			return ChatResult{}, err
		}
		return ChatResult{Replied: false, Action: decision.Action, Reason: decision.Reason, ScheduledAt: &due, TurnID: handle.TurnID}, nil
	}
	// She produced the answer. Whether the platform accepts it is a separate
	// fact and is recorded by the channel after the send attempt.
	if err := s.CompleteTurn(ctx, handle, TurnReply{Content: reply}); err != nil {
		return ChatResult{}, err
	}
	if err := s.st.Mutate(func(st *store.State) error {
		st.Runtime.SocialNeed = clamp(st.Runtime.SocialNeed-5, 0, 100)
		s.st.AppendEvent(st, "chat", "在 "+channelType+" 回复了消息", truncate(reply, 60), p.ID, "")
		return nil
	}); err != nil {
		return ChatResult{}, err
	}
	return ChatResult{Reply: reply, Replied: true, Action: decision.Action, Reason: decision.Reason, TurnID: handle.TurnID}, nil
}

// generateReplyFor produces the reply for a channel turn.
func (s *Service) generateReplyFor(ctx context.Context, p store.Person, scope TurnScope, content, inboundID string, tc TurnTimeContext, images []string) (string, error) {
	if s.LLM() == nil {
		return s.fallbackReply(content), nil
	}
	memories, memoryErr := s.memoriesForScope(ctx, content, time.Time{}, time.Time{}, scope.Viewer(), s.Config().Memory.RetrievalTopK)
	if memoryErr != nil {
		return "", memoryErr
	}
	recent := s.recentConversationText(p.ID, scope.ConversationID, 4, "")
	system := s.PromptForTurn(TurnContext{Scope: scope, Time: tc}, memories, content, recent)
	history, historyErr := s.prepareHistory(ctx, p.ID, scope.ConversationID, inboundID, tc)
	if historyErr != nil {
		return "", historyErr
	}
	// The message being answered is the live user turn and appears exactly
	// once: the history window holds everything before it.
	messages := append([]llm.Message{{Role: llm.RoleSystem, Content: system}}, history...)
	// The image rides on the current turn only. Archive and history stay text:
	// a photo is what the person said now, not something she may replay.
	messages = append(messages, llm.Message{Role: llm.RoleUser, Content: content, ImageURLs: images})
	text, err := s.runTools(ctx, messages, s.toolSpecsForScope(scope), &scope, nil)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(text) == "" {
		return s.fallbackReply(content), nil
	}
	// History lines are rendered as "[time] text", and she copies the shape into
	// her own reply. The label is metadata, so it must not survive into what the
	// person reads.
	return strings.TrimSpace(stripLeakedTimeLabel(text)), nil
}
