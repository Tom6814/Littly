package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestMutationFailureDoesNotPublish(t *testing.T) {
	for _, mode := range []string{"callback", "postgres", "local"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			s, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Mutate(func(st *State) error { st.Meta["value"] = "before"; return nil }); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(filepath.Join(dir, "state.json"))
			if err != nil {
				t.Fatal(err)
			}
			if mode == "postgres" {
				s.savePG = func([]byte) error { return errors.New("unavailable") }
			}
			if mode == "local" {
				s.path = filepath.Join(dir, "missing", "state.json")
			}
			err = s.Mutate(func(st *State) error {
				st.Meta["value"] = "after"
				if mode == "callback" {
					return errors.New("rollback")
				}
				return nil
			})
			if err == nil {
				t.Fatal("expected failure")
			}
			if s.Snapshot().Meta["value"] != "before" {
				t.Fatal("failed state was published")
			}
			after, err := os.ReadFile(filepath.Join(dir, "state.json"))
			if err != nil {
				t.Fatal(err)
			}
			if string(before) != string(after) {
				t.Fatal("failed mutation replaced durable state")
			}
		})
	}
}
func TestAuthoritativeLoaderFailureIsNotFallback(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir)
	if err := s.Mutate(func(st *State) error { st.Meta["local"] = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenWithHooks(dir, func() ([]byte, error) { return nil, errors.New("offline") }, nil); err == nil {
		t.Fatal("loader failure silently used local state")
	}
}
func TestViewCannotMutateStore(t *testing.T) {
	s, _ := Open(t.TempDir())
	_ = s.View(func(st *State) error { st.Meta["leak"] = true; return nil })
	if s.Snapshot().Meta["leak"] != nil {
		t.Fatal("view leaked mutable state")
	}
}
