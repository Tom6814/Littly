package app

import (
	"strings"
	"testing"
)

// TestPromptCarriesActiveProfileFacts
// The standing facts must reach the prompt as structure, not as free text.
func TestPromptCarriesActiveProfileFacts(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "50001", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range []ProfileItemInput{
		{PersonID: alice.ID, Attribute: "nickname", Value: "阿荔", Source: ProfileFromUser},
		{PersonID: alice.ID, Attribute: "likes", Value: "乌龙", Source: ProfileFromUser},
		{PersonID: alice.ID, Attribute: "likes", Value: "凌晨写代码", Source: ProfileFromAgent, Confidence: ProfileGuess},
	} {
		if receipt, err := s.UpsertProfileItem(t.Context(), in); err != nil {
			t.Fatal(err)
		} else if receipt.Kind == ProfileRefused {
			t.Fatalf("refused: %+v", receipt)
		}
	}
	scope := scopeForChat(alice.ID, alice.ID, "snowluma", "private:"+alice.ID, "private")
	prompt := s.PromptForTurn(s.PreviewContext(scope), nil, "", "")
	if !strings.Contains(prompt, "<profile>") {
		t.Fatalf("no profile block:\n%s", prompt)
	}
	if !strings.Contains(prompt, "她怎么叫：阿荔") {
		t.Fatalf("nickname missing:\n%s", prompt)
	}
	if !strings.Contains(prompt, "喜欢：乌龙") {
		t.Fatalf("like missing:\n%s", prompt)
	}
	// A guess is labelled as a guess.
	if !strings.Contains(prompt, "我猜的") {
		t.Fatalf("a guess is presented as fact:\n%s", prompt)
	}
}

// TestPromptExcludesSupersededAndRejectedFacts
// What the person corrected or rejected must not come back on the next turn.
func TestPromptExcludesSupersededAndRejectedFacts(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "50002", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	old, err := s.UpsertProfileItem(t.Context(), profileInput(alice.ID, "nickname", "旧称呼"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetProfileFeedback(t.Context(), old.Item.ID, ProfileFeedbackOutOfDate, ""); err != nil {
		t.Fatal(err)
	}
	wrong, err := s.UpsertProfileItem(t.Context(), profileInput(alice.ID, "topics", "其实不是我说的"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetProfileFeedback(t.Context(), wrong.Item.ID, ProfileFeedbackNotAboutMe, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertProfileItem(t.Context(), profileInput(alice.ID, "nickname", "阿荔")); err != nil {
		t.Fatal(err)
	}

	scope := scopeForChat(alice.ID, alice.ID, "snowluma", "private:"+alice.ID, "private")
	prompt := s.PromptForTurn(s.PreviewContext(scope), nil, "", "")
	if strings.Contains(prompt, "旧称呼") {
		t.Fatalf("an out-of-date fact came back:\n%s", prompt)
	}
	if strings.Contains(prompt, "其实不是我说的") {
		t.Fatalf("a rejected fact came back:\n%s", prompt)
	}
	if !strings.Contains(prompt, "阿荔") {
		t.Fatalf("the corrected value is missing:\n%s", prompt)
	}
}

// TestProfileIsScopedToTheAudience
// One person's profile must never be rendered into another person's conversation.
func TestProfileIsScopedToTheAudience(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "50003", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := s.EnsureContact("snowluma", "50004", "Bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertProfileItem(t.Context(), profileInput(alice.ID, "likes", "只告诉过Alice的事")); err != nil {
		t.Fatal(err)
	}
	scope := scopeForChat(bob.ID, bob.ID, "snowluma", "private:"+bob.ID, "private")
	prompt := s.PromptForTurn(s.PreviewContext(scope), nil, "", "")
	if strings.Contains(prompt, "只告诉过Alice的事") {
		t.Fatalf("alice's fact leaked into bob's prompt:\n%s", prompt)
	}
}
