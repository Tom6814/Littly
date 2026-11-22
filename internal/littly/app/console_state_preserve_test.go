package app

import (
	"testing"

	"github.com/felinics/memoh/internal/littly/store"
)

// TestConsoleWritePreservesUnknownKeys
// The console state is a typed view over one JSONB map. Writing it previously
// replaced the whole map, so any key the struct did not model — a call promise,
// or any field added later — was silently deleted by an unrelated write.
func TestConsoleWritePreservesUnknownKeys(t *testing.T) {
	s := newTestService(t)
	if err := s.st.Mutate(func(st *store.State) error {
		st.Meta["console.v1"] = map[string]any{
			"onboarded":     true,
			"call_promises": []any{map[string]any{"what": "寄书", "needsClarification": "time"}},
			"future_field":  "keep me",
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// An unrelated console write.
	if err := s.st.Mutate(func(st *store.State) error {
		doc, err := readConsole(st)
		if err != nil {
			return err
		}
		doc.Settings["growth.model"] = "m"
		writeConsole(st, doc)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	st := s.st.Snapshot()
	raw, ok := st.Meta["console.v1"].(map[string]any)
	if !ok {
		t.Fatalf("console state is %T", st.Meta["console.v1"])
	}
	if _, ok := raw["future_field"]; !ok {
		t.Fatal("an unmodelled key was deleted by an unrelated write")
	}
	promises, _ := raw["call_promises"].([]any)
	if len(promises) != 1 {
		t.Fatalf("call promises were lost: %+v", raw["call_promises"])
	}
	// The write itself still took effect.
	if raw["settings"] == nil {
		t.Fatal("the intended write did not happen")
	}
	doc, err := readConsole(&st)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.CallPromises) != 1 {
		t.Fatalf("typed read lost the promise: %+v", doc.CallPromises)
	}
}
