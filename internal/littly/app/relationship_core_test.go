package app

import (
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

// TestRelationshipCoreCarriesTheLastRealExchange
// She must know when they actually last spoke, measured from the source archive.
func TestRelationshipCoreCarriesTheLastRealExchange(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "60001", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.AppendMessage(t.Context(), store.Message{
		ID: "m1", PeopleID: alice.ID, Channel: "snowluma",
		ConversationID: "private:" + alice.ID, ConversationType: "private",
		Role: "user", Content: "早", At: s.Now().Add(-5 * time.Hour),
		Origin: store.MessageOriginHuman, TimePrecision: store.PrecisionExact,
	}); err != nil {
		t.Fatal(err)
	}
	scope := scopeForChat(alice.ID, alice.ID, "snowluma", "private:"+alice.ID, "private")
	prompt := s.PromptForTurn(s.PreviewContext(scope), nil, "", "")
	if !strings.Contains(prompt, "<relation>") {
		t.Fatalf("no relation block:\n%s", prompt)
	}
	if !strings.Contains(prompt, "小时") {
		t.Fatalf("the real gap was not reported:\n%s", prompt)
	}
}

// TestRelationshipCoreCarriesOpenPromises
// A promise she made and has not kept must be visible when she talks to that
// person, otherwise she will answer as if she never said it.
func TestRelationshipCoreCarriesOpenPromises(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "60002", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.st.Mutate(func(st *store.State) error {
		doc, err := readConsole(st)
		if err != nil {
			return err
		}
		doc.Schedules = append(doc.Schedules, consoleSchedule{
			ID: "sch1", BotID: "owner", Sender: "owner", Channel: "web",
			FireAt: s.Now().Add(2 * time.Hour), Prompt: "问问她面试怎么样",
			Strictness: 2, Status: "pending",
		})
		writeConsole(st, doc)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	scope := scopeForChat(alice.ID, alice.ID, "snowluma", "private:"+alice.ID, "private")
	prompt := s.PromptForTurn(s.PreviewContext(scope), nil, "", "")
	if !strings.Contains(prompt, "还没做的约定") {
		t.Fatalf("open promise missing:\n%s", prompt)
	}
	if !strings.Contains(prompt, "问问她面试怎么样") {
		t.Fatalf("the promise text missing:\n%s", prompt)
	}
}

// TestRelationshipCoreCarriesAnUntimedPromise
// "I said I would, but nobody picked a time" is still an open promise.
func TestRelationshipCoreCarriesAnUntimedPromise(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "60003", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.st.Mutate(func(st *store.State) error {
		doc, err := readConsole(st)
		if err != nil {
			return err
		}
		doc.CallPromises = append(doc.CallPromises, map[string]any{
			"what": "给她寄那本书", "personId": alice.ID, "needsClarification": "time",
		})
		writeConsole(st, doc)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	scope := scopeForChat(alice.ID, alice.ID, "snowluma", "private:"+alice.ID, "private")
	prompt := s.PromptForTurn(s.PreviewContext(scope), nil, "", "")
	if !strings.Contains(prompt, "没定时间") {
		t.Fatalf("untimed promise missing:\n%s", prompt)
	}
}

// TestRelationshipCoreDoesNotLeakAnotherPersonsPromise
// A promise to Bob must not appear in Alice's conversation.
func TestRelationshipCoreDoesNotLeakAnotherPersonsPromise(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "60004", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := s.EnsureContact("snowluma", "60005", "Bob")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.st.Mutate(func(st *store.State) error {
		doc, err := readConsole(st)
		if err != nil {
			return err
		}
		doc.CallPromises = append(doc.CallPromises, map[string]any{
			"what": "只答应过Bob的事", "personId": bob.ID, "needsClarification": "time",
		})
		writeConsole(st, doc)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	scope := scopeForChat(alice.ID, alice.ID, "snowluma", "private:"+alice.ID, "private")
	prompt := s.PromptForTurn(s.PreviewContext(scope), nil, "", "")
	if strings.Contains(prompt, "只答应过Bob的事") {
		t.Fatalf("bob's promise leaked into alice's prompt:\n%s", prompt)
	}
}

// TestRelationshipCoreDoesNotStateAPriority
// A maintenance position is internal; the prompt must not turn it into a rank she
// could say out loud.
func TestRelationshipCoreDoesNotStateAPriority(t *testing.T) {
	s := newTestService(t)
	alice, err := s.EnsureContact("snowluma", "60006", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	if receipt, err := s.SetPriorityFocus(t.Context(), alice.ID, "manual", "", nil, false); err != nil {
		t.Fatal(err)
	} else if receipt.ResultKind != FocusChanged {
		t.Fatalf("%+v", receipt)
	}
	scope := scopeForChat(alice.ID, alice.ID, "snowluma", "private:"+alice.ID, "private")
	prompt := s.PromptForTurn(s.PreviewContext(scope), nil, "", "")
	for _, forbidden := range []string{"重点关系", "primary", "priority", "排在前", "第一位"} {
		if strings.Contains(prompt, forbidden) {
			t.Fatalf("a maintenance position leaked as a rank: %q\n%s", forbidden, prompt)
		}
	}
}
