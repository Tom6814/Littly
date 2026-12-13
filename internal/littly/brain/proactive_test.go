package brain

import (
	"context"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/store"
)

func TestProactiveGenerateIsIdempotentAndUsesAssistantEvent(t *testing.T) {
	ctx := context.Background()
	eventStore := openConversationStore(t)
	channel := &FakeChannel{Receipts: []DeliveryReceipt{{State: ChannelDeliverySent}}}
	model := &FakeChatModel{}
	model.QueueText("我来提醒你：面试前深呼吸一下，我在。")
	service := NewProactiveService(eventStore, model, channel, kernel.NewVirtualClock(time.Date(2026, 3, 9, 9, 0, 0, 0, time.UTC)), ConversationConfig{})
	request := ProactiveRequest{
		ConversationID: "owner-chat", Channel: "test", RecipientID: "owner",
		CommitmentText: "我明天提醒你面试的事", Occasion: "面试当天早上到了", IdempotencyKey: "goal-1-reminder",
	}
	first, err := service.Generate(ctx, request)
	if err != nil {
		t.Fatalf("first proactive: %v", err)
	}
	second, err := service.Generate(ctx, request)
	if err != nil {
		t.Fatalf("duplicate proactive: %v", err)
	}
	if !second.Duplicate || first.Turn.TurnID != second.Turn.TurnID || model.CallCount() != 1 {
		t.Fatalf("proactive generation not idempotent: %+v %+v calls=%d", first.Turn, second.Turn, model.CallCount())
	}
	if first.AssistantEvent.Role != "assistant" || first.AssistantEvent.ActorID != "littly" || first.AssistantEvent.Kind != store.EventKindMessage {
		t.Fatalf("proactive speech is not an assistant source event: %+v", first.AssistantEvent)
	}
	outbox := NewOutbox(eventStore, channel, kernel.RealClock{})
	turn, err := outbox.DeliverOne(ctx, first.Turn.TurnID)
	if err != nil {
		t.Fatalf("deliver proactive: %v", err)
	}
	if turn.DeliveryState != store.DeliverySent || len(channel.Sent) != 1 {
		t.Fatalf("delivery wrong: %+v channel=%+v", turn, channel.Sent)
	}
}
