package app

import (
	"sort"

	"github.com/felinics/memoh/internal/littly/llm"
)

// The static prompt must not carry a manual for every tool, and the tool count
// must not be maintained by hand. This file derives both the manifest and the
// legacy-name routing from the single table that actually builds the loadout.

// toolAliases maps an old tool name onto its canonical name. The model sees one
// name per capability; a saved transcript, an old prompt or a channel client may
// still call the old one, and it resolves here rather than being registered
// twice.
var toolAliases = map[string]string{
	"memory_write": "memory_submit",
	"remember":     "memory_submit",
}

// CanonicalToolName resolves a possibly historical tool name.
func CanonicalToolName(name string) string {
	if canonical, ok := toolAliases[name]; ok {
		return canonical
	}
	return name
}

// ToolManifestEntry is one row of the real loadout for a scope.
type ToolManifestEntry struct {
	Name      string `json:"name"`
	Canonical string `json:"canonical"`
	Surface   string `json:"surface"`
	// SideEffect states whether calling this tool changes anything persistent.
	// A read-only surface can be offered where a write would be refused.
	SideEffect string `json:"side_effect"` // none|memory|person|message|external
}

// ToolManifest reports what this scope can actually call.
//
// It is derived from toolSpecsForScope, so it cannot drift from the tools that
// are really offered. This replaces maintaining an expected count in prose.
func (s *Service) ToolManifest(scope TurnScope) []ToolManifestEntry {
	specs := s.toolSpecsForScope(scope)
	out := make([]ToolManifestEntry, 0, len(specs))
	for _, spec := range specs {
		name := spec.Function.Name
		out = append(out, ToolManifestEntry{
			Name:       name,
			Canonical:  CanonicalToolName(name),
			Surface:    toolSurfaceFor(scope),
			SideEffect: toolSideEffect(name),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Canonical < out[j].Canonical })
	return out
}

// ToolManifestCounts groups the manifest by surface so a mismatch between what
// is believed and what is offered is visible without counting by hand.
func (s *Service) ToolManifestCounts(scope TurnScope) map[string]int {
	out := map[string]int{}
	for _, entry := range s.ToolManifest(scope) {
		out[entry.Surface]++
	}
	return out
}

// toolSurfaceFor names the surface a loadout belongs to.
func toolSurfaceFor(scope TurnScope) string {
	switch {
	case scope.Internal:
		return "internal"
	case scope.ConversationType == "voice":
		return "voice"
	case scope.ActorID == OwnerID:
		return "owner_private"
	default:
		return "contact"
	}
}

// toolSideEffect classifies what a tool changes. It is used to keep a write
// tool off a surface that would refuse the write, instead of offering a tool
// that is guaranteed to fail.
func toolSideEffect(name string) string {
	switch CanonicalToolName(name) {
	case "memory_submit", "memory_correct", "whisper_write", "diary_write":
		return "memory"
	case "recall_person", "restore_person":
		return "person"
	case "schedule_message", "cancel_schedule", "send_photo", "speak", "start_call", "end_call",
		"mail_send", "mail_reply", "mail_mark_read", "notify":
		return "message"
	case "memory_search", "recall_context", "whisper_search", "file_list", "file_read",
		"web_fetch", "bili_hot", "bili_search", "bili_video", "bili_comments", "x_view",
		"mail_status", "mail_list", "mail_search", "mail_read", "list_schedules",
		"mcp_list_tools", "view_album", "recall":
		return "none"
	default:
		return "external"
	}
}

// canonicalToolName is exposed on the llm tool for tests and diagnostics.
func canonicalToolName(tool llm.Tool) string { return CanonicalToolName(tool.Function.Name) }
