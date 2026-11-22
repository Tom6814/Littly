package app

import (
	"context"
	"testing"
)

func TestPublicContactCannotBorrowOwnerAccountsOrMachine(t *testing.T) {
	s := newTestService(t)
	for _, tool := range []string{"terminal", "x_post", "bili_post", "mcp_call", "restore_person", "start_call", "file_read", "file_write"} {
		if _, err := s.execTool(context.Background(), tool, `{}`, "stranger-id", "group:conversation"); err == nil {
			t.Fatalf("stranger used %s", tool)
		}
	}
	if _, err := s.execTool(context.Background(), "memory_submit", `{"title":"私事","body":"不能公开","visibility":"public"}`, "stranger-id", "private"); err != nil {
		t.Fatal(err)
	}
	all := s.st.Snapshot().Memories
	if len(all) != 1 || all[0].Visibility != "relationship" || all[0].VisibilityPeopleID != "stranger-id" {
		t.Fatalf("unscoped memory %+v", all)
	}
}
