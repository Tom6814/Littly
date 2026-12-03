// Package workbench is Littly's small boundary to its host-owned computer.
package workbench

import (
	"context"
	"time"
)

type Entry struct {
	Name  string `json:"name"`
	IsDir bool   `json:"dir"`
	Size  int64  `json:"size"`
}
type Result struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int32  `json:"exit_code"`
}

// A server host supplies one managed backend. Nil means explicit standalone
// local mode; an installed backend's errors must never cause host fallback.
type Backend interface {
	List(context.Context, string) ([]Entry, error)
	Read(context.Context, string, int64) ([]byte, error)
	Write(context.Context, string, []byte) error
	Exec(context.Context, string, time.Duration) (Result, error)
	Mode() string
}
