package brain

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/store"
)

type ProactiveRequest struct {
	InstanceID        string
	ConversationID    string
	ConversationType  string
	Channel           string
	RecipientID       string
	ParticipantIDs    []string
	AudienceScope     string
	AudiencePeopleIDs []string
	CommitmentText    string
	Occasion          string
	Style             string
	IdempotencyKey    string
}

type ProactiveResult struct {
	Turn           store.ConversationTurn
	AssistantEvent store.SourceEvent
	Tokens         int64
	Duplicate      bool
}

// ProactiveService creates her own outward messages as first-class assistant
// events. It never disguises proactive speech as an inbound human turn.
type ProactiveService struct {
	store   store.EventStore
	model   ChatModel
	channel Channel
	clock   kernel.Clock
	config  ConversationConfig
}

func NewProactiveService(eventStore store.EventStore, model ChatModel, channel Channel, clock kernel.Clock, config ConversationConfig) *ProactiveService {
	if eventStore == nil || model == nil || channel == nil || clock == nil {
		panic("brain: proactive service requires store, model, channel and clock")
	}
	if config.InstanceID == "" {
		config.InstanceID = "littly"
	}
	return &ProactiveService{store: eventStore, model: model, channel: channel, clock: clock, config: config}
}

// SetIdentitySeed keeps proactive speech aligned with the same owner-confirmed
// initial identity conception used by the reactive conversation path.
func (s *ProactiveService) SetIdentitySeed(seed string) {
	s.config.IdentitySeed = seed
}

func (s *ProactiveService) SetIdentity(identity StaticIdentity) {
	s.config.Identity = identity
}

func (s *ProactiveService) Generate(ctx context.Context, request ProactiveRequest) (ProactiveResult, error) {
	if request.InstanceID == "" {
		request.InstanceID = s.config.InstanceID
	}
	if strings.TrimSpace(request.ConversationID) == "" || strings.TrimSpace(request.RecipientID) == "" || strings.TrimSpace(request.CommitmentText) == "" || strings.TrimSpace(request.IdempotencyKey) == "" {
		return ProactiveResult{}, fmt.Errorf("proactive request requires conversation, recipient, commitment and idempotency key")
	}
	turnID := proactiveID("turn", request.IdempotencyKey)
	if existing, found, err := s.store.Turn(ctx, turnID); err != nil {
		return ProactiveResult{}, err
	} else if found {
		result := ProactiveResult{Turn: existing, Duplicate: true}
		if existing.AssistantEventID != "" {
			if event, ok, err := s.store.CurrentEvent(ctx, existing.AssistantEventID); err == nil && ok {
				result.AssistantEvent = event
			}
		}
		return result, nil
	}
	ctx, corrID := kernel.EnsureCorrelationID(ctx)
	messages, composed := s.messages(request)
	response, err := s.model.Chat(ctx, ChatRequest{
		Route: "proactive", Messages: messages,
		Metadata: map[string]string{
			"phase": "act", "correlation_id": corrID,
			"prompt_task_id": string(composed.TaskID), "prompt_version": composed.Version,
			"prompt_hash": composed.Hash, "prompt_modules": strings.Join(PromptModuleIDs(composed.Modules), ","),
		},
	})
	if err != nil {
		return ProactiveResult{}, err
	}
	content := strings.TrimSpace(response.Message.Content)
	if content == "" {
		return ProactiveResult{}, fmt.Errorf("proactive model returned empty content")
	}
	now := s.clock.Now()
	eventID := proactiveID("evt", request.IdempotencyKey)
	if request.ConversationType == "" {
		request.ConversationType = "private"
	}
	if request.AudienceScope == "" {
		if request.ConversationType == "group" {
			request.AudienceScope = store.AudienceGroupShared
		} else {
			request.AudienceScope = store.AudienceDyadPrivate
		}
	}
	if len(request.AudiencePeopleIDs) == 0 && request.AudienceScope == store.AudienceDyadPrivate {
		request.AudiencePeopleIDs = []string{request.RecipientID}
	}
	if len(request.ParticipantIDs) == 0 {
		request.ParticipantIDs = []string{request.RecipientID, request.InstanceID}
	}
	assistant := store.SourceEvent{
		ID: eventID, PersonID: request.InstanceID, ConversationID: request.ConversationID,
		ConversationType: request.ConversationType, Channel: request.Channel,
		ActorID: request.InstanceID, PeerID: request.RecipientID, ParticipantIDs: request.ParticipantIDs,
		AudienceScope: request.AudienceScope, AudiencePeopleIDs: request.AudiencePeopleIDs,
		Role: "assistant", Kind: store.EventKindMessage, Content: content,
		Payload:    map[string]any{"proactive": true, "occasion": request.Occasion},
		OccurredAt: now, RecordedAt: now, TurnID: turnID, RequestKey: request.IdempotencyKey,
		CorrelationID: corrID,
	}
	turn := store.ConversationTurn{
		TurnID: turnID, PersonID: request.InstanceID, ConversationID: request.ConversationID,
		ConversationType: request.ConversationType, Channel: request.Channel,
		ActorID: request.InstanceID, AudienceID: request.RecipientID, AssistantEventID: eventID,
		Status: store.TurnCompleted, StartedAt: now, FinishedAt: &now, Attempt: 1,
		DeliveryState: store.DeliveryNotAttempted, CorrelationID: corrID,
	}
	err = s.store.WithTx(ctx, func(tx store.StoreTx) error {
		if _, err := tx.AppendEvents(assistant); err != nil {
			return err
		}
		return tx.PutTurn(turn)
	})
	if err != nil {
		return ProactiveResult{}, err
	}
	return ProactiveResult{Turn: turn, AssistantEvent: assistant, Tokens: response.Usage.TotalTokens}, nil
}

func (s *ProactiveService) messages(request ProactiveRequest) ([]Message, ComposedPrompt) {
	occasion := strings.TrimSpace(request.Occasion)
	if occasion == "" {
		occasion = "到了该履行这件事的时候"
	}
	task := PromptTaskProactiveCommitment
	if request.Style == "self_initiated_social" {
		task = PromptTaskProactiveSelfSocial
	}
	composed, err := NewPromptComposer().Compose(task, map[string]string{"IdentityLine": renderIdentity(s.config.Identity)})
	if err != nil {
		panic(fmt.Sprintf("compose proactive prompt: %v", err))
	}
	messages := []Message{{Role: RoleSystem, Content: composed.System}}
	if seed := strings.TrimSpace(s.config.IdentitySeed); seed != "" {
		messages = append(messages, Message{Role: RoleSystem, Content: "这是你最初形成身份时的设想和基础信息；它是理解自己的参考，不是必须逐条执行的命令。\n" + seed})
	}
	place := ChannelSocialContext(request.Channel, request.ConversationType)
	if place != "" {
		place += " "
	}
	if request.Style == "self_initiated_social" {
		messages = append(messages, Message{Role: RoleUser, Content: fmt.Sprintf("%s%s。你心里的愿望是：%s。请用第一人称自然开口。", place, occasion, strings.TrimSpace(request.CommitmentText))})
		return messages, composed
	}
	messages = append(messages, Message{Role: RoleUser, Content: fmt.Sprintf("%s%s。你之前说过：%s。请用第一人称对对方开口。", place, occasion, strings.TrimSpace(request.CommitmentText))})
	return messages, composed
}

func proactiveID(prefix, key string) string {
	sum := sha256.Sum256([]byte(prefix + "\x00" + key))
	return fmt.Sprintf("%s_proactive_%x", prefix, sum[:12])
}

func renderIdentity(identity StaticIdentity) string {
	name := identity.Name
	if name == "" {
		name = "Littly"
	}
	nature := strings.TrimSpace(identity.Nature)
	if nature == "" {
		nature = "一个连续存在的数字人"
	}
	line := fmt.Sprintf("你是 %s，%s。", name, nature)
	if nickname := strings.TrimSpace(identity.Nickname); nickname != "" {
		line += fmt.Sprintf("在亲近称呼中，你也可以被称为 %s。", nickname)
	}
	if birthDate := strings.TrimSpace(identity.BirthDate); birthDate != "" {
		line += fmt.Sprintf("你的生日是 %s；它是日历日期，不是固定年龄。", birthDate)
	}
	return line
}
