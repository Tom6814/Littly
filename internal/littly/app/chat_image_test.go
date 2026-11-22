package app

import (
	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/llm"
	"strings"
	"testing"
)

// TestChatImagesReachTheModel
// An attached image must ride on the current turn as an image part, not be
// flattened into the text.
func TestChatImagesReachTheModel(t *testing.T) {
	s := newTestService(t)
	f := &inspectingLLM{}
	// UpdateConfig rebuilds the client, so the fake is installed after it.
	_ = s.UpdateConfig(func(cfg *config.Config) { cfg.Brain.Vision = true })
	s.SetLLM(f)
	img := "data:image/png;base64,iVBORw0KGgo="
	if _, err := s.HandleChatWithOptions(t.Context(), "看看这个", ChatOptions{
		ReceivedKnown: true, Origin: "human", Images: []string{img},
	}); err != nil {
		t.Fatal(err)
	}
	if len(f.requests) == 0 {
		t.Fatal("the model was never called")
	}
	var found bool
	for _, m := range f.requests[len(f.requests)-1].Messages {
		if len(m.ImageURLs) > 0 && m.ImageURLs[0] == img {
			found = true
		}
	}
	if !found {
		t.Fatal("the image did not reach the model")
	}
}

// TestChatImagesAreNotArchived
// A photo shared in a chat is not a memory she may resurrect and redisplay.
func TestChatImagesAreNotArchived(t *testing.T) {
	s := newTestService(t)
	f := &inspectingLLM{}
	// UpdateConfig rebuilds the client, so the fake is installed after it.
	_ = s.UpdateConfig(func(cfg *config.Config) { cfg.Brain.Vision = true })
	s.SetLLM(f)
	if _, err := s.HandleChatWithOptions(t.Context(), "看看这个", ChatOptions{
		ReceivedKnown: true, Origin: "human",
		Images: []string{"data:image/png;base64,iVBORw0KGgo="},
	}); err != nil {
		t.Fatal(err)
	}
	for _, m := range s.allArchiveMessages() {
		if strings.Contains(m.Content, "base64") || strings.Contains(m.Content, "iVBOR") {
			t.Fatalf("image bytes were archived: %+v", m)
		}
	}
}

// TestChatImageValidation
// Only inline image data is accepted: a remote URL would make the server reach
// arbitrary hosts, and a filesystem path would let it read local files.
func TestChatImageValidation(t *testing.T) {
	if _, err := normalizeChatImages(nil); err != nil {
		t.Fatalf("no images rejected: %v", err)
	}
	// A plain image is fine.
	if got, err := normalizeChatImages([]string{"data:image/png;base64,iVBORw0KGgo="}); err != nil || len(got) != 1 {
		t.Fatalf("valid image rejected: %v", err)
	}
	for _, bad := range []string{
		"https://example.com/a.png",
		"/etc/passwd",
		"data:image/png,notbase64",
		"data:text/plain;base64,aGVsbG8=",
	} {
		if _, err := normalizeChatImages([]string{bad}); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	// Too many attachments is refused.
	many := make([]string, chatImageLimit+1)
	for i := range many {
		many[i] = "data:image/png;base64,iVBORw0KGgo="
	}
	if _, err := normalizeChatImages(many); err == nil {
		t.Fatal("accepted too many images")
	}
}

// TestProtocolsThatCannotCarryImagesSaySo
// Images are only representable in the OpenAI-compatible and Responses shapes.
// Sent to a protocol that has no image part they would be dropped silently, and
// she would answer a picture she never saw.
func TestProtocolsThatCannotCarryImagesSaySo(t *testing.T) {
	// This is a guard on the shared client contract: every protocol either
	// renders the image or refuses, and none of them may ignore it.
	for _, format := range []string{"openai", "responses"} {
		if !llm.CarriesImages(format) {
			t.Fatalf("%s should carry images", format)
		}
	}
	for _, format := range []string{"anthropic", "google"} {
		// Anthropic and Gemini do support images, but this client does not
		// render them yet; refusing is honest, dropping them is not.
		if llm.CarriesImages(format) {
			t.Fatalf("%s is reported as carrying images but does not render them", format)
		}
	}
}

// TestImagesAreRefusedWhenTheModelCannotReadThem
// The switch that says "this model reads images" is the same one that governs
// the album captioner. If it is off, an attached picture must be refused rather
// than dropped: the person would otherwise believe it was seen.
func TestImagesAreRefusedWhenTheModelCannotReadThem(t *testing.T) {
	s := newTestService(t)
	f := &inspectingLLM{}
	s.SetLLM(f)
	img := "data:image/png;base64,iVBORw0KGgo="
	// Off by default.
	_, err := s.HandleChatWithOptions(t.Context(), "看看", ChatOptions{
		ReceivedKnown: true, Origin: "human", Images: []string{img},
	})
	if err == nil {
		t.Fatal("an unreadable image was accepted")
	}
	if len(f.requests) != 0 {
		t.Fatal("the model was called anyway")
	}
	// Turn the capability on: the same message now goes through.
	if err := s.UpdateConfig(func(cfg *config.Config) { cfg.Brain.Vision = true }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HandleChatWithOptions(t.Context(), "看看", ChatOptions{
		ReceivedKnown: true, Origin: "human", Images: []string{img},
	}); err != nil {
		t.Fatalf("image refused after enabling vision: %v", err)
	}
}
