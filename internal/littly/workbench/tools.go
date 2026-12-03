package workbench

import (
	"context"
	"encoding/json"
)

type ToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}
type Approval struct {
	ID     string         `json:"id"`
	Tool   string         `json:"tool"`
	Status string         `json:"status"`
	Input  map[string]any `json:"input"`
}

// HostTools retains ownership in Memoh's providers, configuration and approval
// service. Littly only adapts the tool protocol and displays pending decisions.
type HostTools interface {
	Specs() []ToolSpec
	Execute(context.Context, string, json.RawMessage, string) (string, error)
	Approvals(context.Context) ([]Approval, error)
	Resolve(context.Context, string, bool) error
}
