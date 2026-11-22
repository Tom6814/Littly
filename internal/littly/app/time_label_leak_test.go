package app

import (
	"context"
	"strings"
	"testing"

	"github.com/felinics/memoh/internal/littly/llm"
)

// TestLeakedTimeLabelIsStripped
// History lines are rendered as "[date time] text". Because past replies carry
// that shape too, she copies it into her own answer and the timestamp then shows
// up inside the chat bubble as if she had typed it.
func TestLeakedTimeLabelIsStripped(t *testing.T) {
	cases := map[string]string{
		"[2026-11-22 23:02] 嗯？突然这么叫，我还以为你要说什么正经的呢。": "嗯？突然这么叫，我还以为你要说什么正经的呢。",
		"[2026-11-22 23:02]嗯":     "嗯",
		"   [2026-11-22 23:02] 好": "好",
		// Ordinary text is untouched.
		"嗯，怎么了":       "嗯，怎么了",
		"[图片] 这是今天拍的": "[图片] 这是今天拍的",
		"凌晨三点":        "凌晨三点",
	}
	for in, want := range cases {
		if got := stripLeakedTimeLabel(in); got != want {
			t.Fatalf("%q -> %q, want %q", in, got, want)
		}
	}
}

// TestReplyWithALeakedLabelIsStoredClean
// The strip has to happen before the reply is archived, or the person sees the
// artefact and the next turn learns the bad habit again.
func TestReplyWithALeakedLabelIsStoredClean(t *testing.T) {
	s := newTestService(t)
	s.SetLLM(staticLLM{content: "[2026-11-22 23:02] 嗯，我在。\n还有一句。"})
	res, err := s.HandleChatWithOptions(t.Context(), "在吗", ChatOptions{ReceivedKnown: true, Origin: "human"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(res.Reply, "[") {
		t.Fatalf("label survived: %q", res.Reply)
	}
	if !strings.HasPrefix(res.Reply, "嗯") {
		t.Fatalf("reply mangled: %q", res.Reply)
	}
}

// staticLLM answers every call with the same text, so a tool round trip cannot
// replace the reply being tested with an empty one.
type staticLLM struct{ content string }

func (s staticLLM) Model() string { return "static" }
func (s staticLLM) Chat(_ context.Context, _ llm.Request) (llm.Response, error) {
	return llm.Response{Content: s.content}, nil
}
