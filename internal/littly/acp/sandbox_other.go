//go:build !linux

package acp

import (
	"context"
	"fmt"
)

type unsupportedCommandRunner struct{}

func newCommandRunner() commandRunner { return unsupportedCommandRunner{} }

func (unsupportedCommandRunner) Run(context.Context, string, []string) ([]byte, error) {
	return nil, fmt.Errorf("acp command execution requires the linux namespace sandbox")
}

func ProbeNamespaceSandbox(context.Context) error {
	return fmt.Errorf("namespace sandbox requires linux")
}
