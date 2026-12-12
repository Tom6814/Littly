package brain

import (
	"context"
	"errors"
	"sync"
)

var ErrFakeModelExhausted = errors.New("fake chat model response queue exhausted")

type fakeModelResult struct {
	response ChatResponse
	err      error
}

// FakeChatModel is the deterministic model seam for golden tests. It records
// every request and either replays queued results or delegates to Handler.
type FakeChatModel struct {
	mu       sync.Mutex
	queue    []fakeModelResult
	Handler  func(context.Context, ChatRequest) (ChatResponse, error)
	Requests []ChatRequest
}

func (f *FakeChatModel) QueueText(content string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queue = append(f.queue, fakeModelResult{response: ChatResponse{
		Message:      Message{Role: RoleAssistant, Content: content},
		FinishReason: "stop",
	}})
}

func (f *FakeChatModel) Queue(response ChatResponse, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queue = append(f.queue, fakeModelResult{response: response, err: err})
}

func (f *FakeChatModel) Chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	if err := ctx.Err(); err != nil {
		return ChatResponse{}, err
	}
	f.mu.Lock()
	f.Requests = append(f.Requests, cloneChatRequest(req))
	if len(f.queue) > 0 {
		result := f.queue[0]
		f.queue = f.queue[1:]
		handler := f.Handler
		f.mu.Unlock()
		if result.response.Message.Role == "" && result.err == nil && handler != nil {
			return handler(ctx, req)
		}
		return result.response, result.err
	}
	handler := f.Handler
	f.mu.Unlock()
	if handler != nil {
		return handler(ctx, req)
	}
	return ChatResponse{}, ErrFakeModelExhausted
}

func (f *FakeChatModel) CallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.Requests)
}

func (f *FakeChatModel) CallsWithMetadata(key, value string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	count := 0
	for _, req := range f.Requests {
		if req.Metadata[key] == value {
			count++
		}
	}
	return count
}

func cloneChatRequest(req ChatRequest) ChatRequest {
	clone := req
	clone.Messages = append([]Message(nil), req.Messages...)
	clone.Tools = append([]ToolSchema(nil), req.Tools...)
	if req.Metadata != nil {
		clone.Metadata = make(map[string]string, len(req.Metadata))
		for key, value := range req.Metadata {
			clone.Metadata[key] = value
		}
	}
	return clone
}
