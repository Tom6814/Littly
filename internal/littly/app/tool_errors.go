package app

import (
	"fmt"
	"strings"
)

// A tool that cannot run must say why in a way a caller can branch on. Before
// this, every refusal was the same shape of prose — "tool is restricted to the
// owner context", "unknown tool" — so neither the model nor an operator could
// tell a permission problem from a missing configuration or a surface that has no
// such capability at all. The model then either retried the impossible call or
// narrated the failure as a personal refusal.

// ToolUnavailableReason is the machine-readable reason a call could not run.
type ToolUnavailableReason string

const (
	// ToolReasonUnsupportedSurface means this surface has no such capability.
	// Retrying will never work.
	ToolReasonUnsupportedSurface ToolUnavailableReason = "unsupported_surface"
	// ToolReasonMissingConfig means the capability exists but is not configured
	// (no mail account, no browser, no MCP server, no model).
	ToolReasonMissingConfig ToolUnavailableReason = "missing_config"
	// ToolReasonNotPermitted means the current actor may not call it.
	ToolReasonNotPermitted ToolUnavailableReason = "not_permitted"
	// ToolReasonDisabled means an operator turned it off.
	ToolReasonDisabled ToolUnavailableReason = "disabled"
	// ToolReasonUnavailable means it should work but does not right now.
	ToolReasonUnavailable ToolUnavailableReason = "unavailable"
	// ToolReasonBadArguments means the call itself was malformed.
	ToolReasonBadArguments ToolUnavailableReason = "bad_arguments"
)

// ToolError is a tool failure carrying a reason code.
type ToolError struct {
	Reason ToolUnavailableReason
	Detail string
}

func (e *ToolError) Error() string {
	if strings.TrimSpace(e.Detail) == "" {
		return string(e.Reason)
	}
	return string(e.Reason) + ": " + e.Detail
}

// toolErrorf builds a typed tool error.
func toolErrorf(reason ToolUnavailableReason, format string, args ...any) error {
	return &ToolError{Reason: reason, Detail: fmt.Sprintf(format, args...)}
}

// toolErrorReason extracts the reason from an error, defaulting to unavailable.
func toolErrorReason(err error) ToolUnavailableReason {
	if err == nil {
		return ""
	}
	if typed, ok := err.(*ToolError); ok {
		return typed.Reason
	}
	return ToolReasonUnavailable
}

// toolResultError renders a failed tool call for the model.
//
// The reason is a stable token so the model can tell "I am not allowed" from
// "this is not configured" and stop retrying the impossible ones. The prose is
// kept because it still has to read like a fact about the tool, not a mood.
func toolResultError(err error) string {
	reason := toolErrorReason(err)
	if reason == "" {
		return "error: " + err.Error()
	}
	return fmt.Sprintf("error[%s]: %s", reason, strings.TrimPrefix(err.Error(), string(reason)+": "))
}

// toolReasonLabel is the human-readable explanation used in the manifest, so an
// operator sees the same reason the model does.
func toolReasonLabel(reason ToolUnavailableReason) string {
	switch reason {
	case ToolReasonUnsupportedSurface:
		return "这个场景没有该能力"
	case ToolReasonMissingConfig:
		return "尚未配置"
	case ToolReasonNotPermitted:
		return "当前身份不能用"
	case ToolReasonDisabled:
		return "已被关闭"
	case ToolReasonBadArguments:
		return "参数不合法"
	default:
		return "暂时不可用"
	}
}
