package app

import "testing"

func profileInput(person, attribute, value string) ProfileItemInput {
	return ProfileItemInput{PersonID: person, Attribute: attribute, Value: value, Source: ProfileFromUser}
}

// TestProfileItemKeepsHistoryWhenValueChanges
// A nickname change must not erase the old one: "she used to call him 小李" is
// part of the relationship, not noise.
func TestProfileItemKeepsHistoryWhenValueChanges(t *testing.T) {
	s := newTestService(t)
	addPerson(t, s, "p-li", "李")
	first, err := s.UpsertProfileItem(t.Context(), profileInput("p-li", "nickname", "小李"))
	if err != nil {
		t.Fatal(err)
	}
	if first.Item.Status != ProfileActive {
		t.Fatalf("first item %+v", first.Item)
	}
	second, err := s.UpsertProfileItem(t.Context(), profileInput("p-li", "nickname", "阿李"))
	if err != nil {
		t.Fatal(err)
	}
	if second.Kind != ProfileReplaced {
		t.Fatalf("second result %q", second.Kind)
	}
	if second.Item.Supersedes != first.Item.ID {
		t.Fatalf("supersedes %q, want %q", second.Item.Supersedes, first.Item.ID)
	}
	active := s.ActiveProfileItems("p-li")
	if len(active) != 1 || active[0].Value != "阿李" {
		t.Fatalf("active items %+v", active)
	}
	// The old value survives as superseded history.
	all := s.ProfileItems("p-li")
	if len(all) != 2 {
		t.Fatalf("history kept %d items", len(all))
	}
}

// TestProfileItemDoesNotDuplicateTheSameFact
// Saying the same thing twice adds evidence, not rows.
func TestProfileItemDoesNotDuplicateTheSameFact(t *testing.T) {
	s := newTestService(t)
	addPerson(t, s, "p-tea", "茶")
	in := profileInput("p-tea", "likes", "乌龙")
	in.EvidenceIDs = []string{"evt-1"}
	if _, err := s.UpsertProfileItem(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	in.EvidenceIDs = []string{"evt-2"}
	receipt, err := s.UpsertProfileItem(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Kind != ProfileUnchanged {
		t.Fatalf("repeat result %q", receipt.Kind)
	}
	active := s.ActiveProfileItems("p-tea")
	if len(active) != 1 {
		t.Fatalf("duplicate rows: %+v", active)
	}
	if len(active[0].EvidenceIDs) != 2 {
		t.Fatalf("evidence not merged: %+v", active[0].EvidenceIDs)
	}
}

// TestListAttributesAccumulate
// Likes are a list: two likes are two facts, not a replacement.
func TestListAttributesAccumulate(t *testing.T) {
	s := newTestService(t)
	addPerson(t, s, "p-list", "清单")
	for _, v := range []string{"乌龙", "拿铁"} {
		if _, err := s.UpsertProfileItem(t.Context(), profileInput("p-list", "likes", v)); err != nil {
			t.Fatal(err)
		}
	}
	active := s.ActiveProfileItems("p-list")
	if len(active) != 2 {
		t.Fatalf("list attribute collapsed: %+v", active)
	}
}

// TestAgentCannotInferASensitiveFact
// A guess about someone's body, health or identity must never be stored as a
// fact about a real person.
func TestAgentCannotInferASensitiveFact(t *testing.T) {
	s := newTestService(t)
	addPerson(t, s, "p-body", "身体")
	for _, attribute := range []string{"health", "allergy", "religion", "sexuality", "income"} {
		receipt, err := s.UpsertProfileItem(t.Context(), ProfileItemInput{
			PersonID: "p-body", Attribute: attribute, Value: "猜的",
			Source: ProfileFromAgent, EvidenceIDs: []string{"evt-1"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if receipt.Kind != ProfileRefused || receipt.ReasonCode != "sensitive_attribute" {
			t.Fatalf("%s: %+v", attribute, receipt)
		}
	}
	// What the person said themselves is allowed, with evidence.
	receipt, err := s.UpsertProfileItem(t.Context(), ProfileItemInput{
		PersonID: "p-body", Attribute: "allergy", Value: "花生",
		Source: ProfileFromUser, EvidenceIDs: []string{"evt-2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Kind != ProfileStored {
		t.Fatalf("a stated allergy was refused: %+v", receipt)
	}
}

// TestAgentInferenceIsNeverCertain
// Her own guess may exist, but it is labelled as a guess.
func TestAgentInferenceIsNeverCertain(t *testing.T) {
	s := newTestService(t)
	addPerson(t, s, "p-guess", "猜")
	receipt, err := s.UpsertProfileItem(t.Context(), ProfileItemInput{
		PersonID: "p-guess", Attribute: "topics", Value: "可能喜欢摄影",
		Source: ProfileFromAgent, Confidence: ProfileCertain,
	})
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Item.Confidence == ProfileCertain {
		t.Fatal("an inference was stored as certain")
	}
}

// TestSensitiveFactNeedsEvidence
// A body fact with no source is not a fact.
func TestSensitiveFactNeedsEvidence(t *testing.T) {
	s := newTestService(t)
	addPerson(t, s, "p-noev", "无据")
	receipt, err := s.UpsertProfileItem(t.Context(), ProfileItemInput{
		PersonID: "p-noev", Attribute: "health", Value: "失眠",
		Source: ProfileFromUser,
	})
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Kind != ProfileRefused || receipt.ReasonCode != ReasonNoEvidence {
		t.Fatalf("%+v", receipt)
	}
}

// TestTheThreeFeedbackAnswersMeanDifferentThings
// "used to be true" keeps the history; "never about me" removes it; "correct"
// fixes the value.
func TestTheThreeFeedbackAnswersMeanDifferentThings(t *testing.T) {
	s := newTestService(t)
	addPerson(t, s, "p-fb", "反馈")

	// out_of_date: stops being used, stays visible as history.
	old, err := s.UpsertProfileItem(t.Context(), profileInput("p-fb", "nickname", "旧称"))
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := s.SetProfileFeedback(t.Context(), old.Item.ID, ProfileFeedbackOutOfDate, "")
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Item.Status != ProfileSuperseded {
		t.Fatalf("out_of_date status %q", receipt.Item.Status)
	}
	for _, item := range s.ActiveProfileItems("p-fb") {
		if item.ID == old.Item.ID {
			t.Fatal("an out-of-date item is still used")
		}
	}
	if len(s.ProfileItems("p-fb")) != 1 {
		t.Fatal("out_of_date should not delete the history")
	}

	// not_about_me: rejected and excluded.
	wrong, err := s.UpsertProfileItem(t.Context(), profileInput("p-fb", "topics", "其实不是我"))
	if err != nil {
		t.Fatal(err)
	}
	receipt, err = s.SetProfileFeedback(t.Context(), wrong.Item.ID, ProfileFeedbackNotAboutMe, "")
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Item.Status != ProfileRejected {
		t.Fatalf("not_about_me status %q", receipt.Item.Status)
	}
	if active := s.ActiveProfileItems("p-fb"); len(active) != 0 {
		t.Fatalf("rejected item still in use: %+v", active)
	}

	// correct: fixes the value and makes it certain.
	right, err := s.UpsertProfileItem(t.Context(), profileInput("p-fb", "cadence", "半夜"))
	if err != nil {
		t.Fatal(err)
	}
	receipt, err = s.SetProfileFeedback(t.Context(), right.Item.ID, ProfileFeedbackCorrect, "凌晨")
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Item.Value != "凌晨" || receipt.Item.Confidence != ProfileCertain {
		t.Fatalf("correction not applied: %+v", receipt.Item)
	}
}

// TestUnknownFeedbackIsRefused
func TestUnknownFeedbackIsRefused(t *testing.T) {
	s := newTestService(t)
	addPerson(t, s, "p-bad", "坏输入")
	item, err := s.UpsertProfileItem(t.Context(), profileInput("p-bad", "name", "名字"))
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := s.SetProfileFeedback(t.Context(), item.Item.ID, ProfileFeedback("whatever"), "")
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Kind != ProfileRefused || receipt.ReasonCode != "unknown_feedback" {
		t.Fatalf("%+v", receipt)
	}
	if receipt, err := s.SetProfileFeedback(t.Context(), "nope", ProfileFeedbackCorrect, ""); err != nil {
		t.Fatal(err)
	} else if receipt.ReasonCode != ReasonTargetMissing {
		t.Fatalf("missing item %+v", receipt)
	}
}

// TestProfileItemRejectsEmptyAndUnknownPerson
func TestProfileItemRejectsEmptyAndUnknownPerson(t *testing.T) {
	s := newTestService(t)
	for _, in := range []ProfileItemInput{
		{PersonID: "", Attribute: "name", Value: "x"},
		{PersonID: "p-x", Attribute: "", Value: "x"},
		{PersonID: "p-x", Attribute: "name", Value: "   "},
	} {
		receipt, err := s.UpsertProfileItem(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		if receipt.Kind != ProfileRefused || receipt.ReasonCode != ReasonInvalidScope {
			t.Fatalf("%+v", receipt)
		}
	}
	receipt, err := s.UpsertProfileItem(t.Context(), profileInput("nobody", "name", "x"))
	if err != nil {
		t.Fatal(err)
	}
	if receipt.ReasonCode != ReasonTargetMissing {
		t.Fatalf("%+v", receipt)
	}
}

// TestProfileItemsAreScopedPerPerson
// One person's fact is not another's.
func TestProfileItemsAreScopedPerPerson(t *testing.T) {
	s := newTestService(t)
	addPerson(t, s, "p-a", "A")
	addPerson(t, s, "p-b", "B")
	if _, err := s.UpsertProfileItem(t.Context(), profileInput("p-a", "likes", "乌龙")); err != nil {
		t.Fatal(err)
	}
	if items := s.ActiveProfileItems("p-b"); len(items) != 0 {
		t.Fatalf("leaked: %+v", items)
	}
	if active := s.ActiveProfileItems("p-a"); len(active) != 1 {
		t.Fatalf("p-a lost its item: %+v", active)
	}
}
