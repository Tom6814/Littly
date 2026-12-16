package acp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tom6814/littly/internal/littly/store"
)

// WorkspaceExecutor is a deliberately small local executor. It proves the ACP
// contract end to end without pretending that an unsandboxed process can
// safely perform arbitrary shell, credential or publish actions.
type commandRunner interface {
	Run(ctx context.Context, dir string, argv []string) ([]byte, error)
}

type WorkspaceExecutor struct {
	Root         string
	CommandAllow []string
	Timeout      time.Duration
	commands     commandRunner
	fetcher      URLFetcher
}

func NewWorkspaceExecutor(root string) (*WorkspaceExecutor, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("workspace root is required")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, err
	}
	return &WorkspaceExecutor{Root: abs, CommandAllow: nil, Timeout: 30 * time.Second, commands: newCommandRunner(), fetcher: NewSafeHTTPFetcher(10*time.Second, 256*1024)}, nil
}

func (e *WorkspaceExecutor) ExecuteStep(ctx context.Context, contract store.WorkContract, action Action) (StepResult, error) {
	if action.Parameters["done"] == "true" && !e.doneCanBeHonest(contract, action) {
		return StepResult{}, fmt.Errorf("done requires the contracted artifact %q to exist and be non-empty", contract.OutputArtifact)
	}
	var result StepResult
	var err error
	switch action.Kind {
	case "read_file":
		result, err = e.readFile(action)
	case "write_file":
		result, err = e.writeFile(action)
	case "run_command":
		result, err = e.runCommand(ctx, action)
	case "fetch_url":
		result, err = e.fetchURL(ctx, action)
	default:
		return StepResult{}, fmt.Errorf("workspace executor does not implement action kind %q", action.Kind)
	}
	if err != nil {
		return result, err
	}
	if result.Done && !e.artifactExists(contract.OutputArtifact) {
		return result, fmt.Errorf("done step did not leave contracted artifact %q non-empty", contract.OutputArtifact)
	}
	return result, nil
}

func (e *WorkspaceExecutor) doneCanBeHonest(contract store.WorkContract, action Action) bool {
	if action.Kind == "write_file" && filepath.ToSlash(action.Target) == filepath.ToSlash(contract.OutputArtifact) {
		return true
	}
	return e.artifactExists(contract.OutputArtifact)
}

func (e *WorkspaceExecutor) artifactExists(target string) bool {
	if strings.TrimSpace(target) == "" {
		return false
	}
	path, err := e.resolve(target)
	if err != nil {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

func (e *WorkspaceExecutor) resolve(target string) (string, error) {
	return ResolveWorkspacePath(e.Root, target)
}

// ResolveWorkspacePath resolves one user/contract supplied artifact path while
// rejecting absolute paths, dot-dot escape, and symlink escape. It is shared by
// execution and owner inspection so neither path accidentally widens authority.
func ResolveWorkspacePath(workspaceRoot, target string) (string, error) {
	if strings.TrimSpace(target) == "" || filepath.IsAbs(target) {
		return "", fmt.Errorf("workspace target must be a relative path")
	}
	root, err := filepath.EvalSymlinks(workspaceRoot)
	if err != nil {
		return "", err
	}
	path := filepath.Join(root, filepath.Clean(target))
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("workspace target escapes root")
	}
	// Resolve the nearest existing ancestor so a symlink inside the workspace
	// cannot turn read/write actions into filesystem escape.
	ancestor := path
	for {
		resolved, err := filepath.EvalSymlinks(ancestor)
		if err == nil {
			rel, err := filepath.Rel(root, resolved)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return "", fmt.Errorf("workspace symlink escapes root")
			}
			break
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor || parent == "." {
			break
		}
		ancestor = parent
	}
	return path, nil
}

func (e *WorkspaceExecutor) readFile(action Action) (StepResult, error) {
	path, err := e.resolve(action.Target)
	if err != nil {
		return StepResult{}, err
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return StepResult{}, err
	}
	evidence := string(content)
	if len(evidence) > 1000 {
		evidence = evidence[:1000]
	}
	sum := sha256.Sum256(content)
	return StepResult{Evidence: evidence, ArtifactRef: "sha256:" + hex.EncodeToString(sum[:])}, nil
}

func (e *WorkspaceExecutor) writeFile(action Action) (StepResult, error) {
	path, err := e.resolve(action.Target)
	if err != nil {
		return StepResult{}, err
	}
	content := action.Parameters["content"]
	old, readErr := os.ReadFile(path)
	rollback := "absent"
	if readErr == nil {
		sum := sha256.Sum256(old)
		rollback = "sha256:" + hex.EncodeToString(sum[:])
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return StepResult{}, err
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return StepResult{}, err
	}
	return StepResult{ArtifactRef: filepath.ToSlash(action.Target), Evidence: "file written", Rollback: rollback, Done: action.Parameters["done"] == "true", Tokens: int64(len(content) / 4)}, nil
}

func (e *WorkspaceExecutor) fetchURL(ctx context.Context, action Action) (StepResult, error) {
	if e.fetcher == nil {
		return StepResult{}, fmt.Errorf("url reading is not configured")
	}
	rawURL := strings.TrimSpace(action.Target)
	if rawURL == "" {
		rawURL = strings.TrimSpace(action.Parameters["url"])
	}
	body, contentType, err := e.fetcher.FetchURL(ctx, rawURL)
	if err != nil {
		return StepResult{}, err
	}
	evidence := strings.TrimSpace(contentType) + "\n" + string(body)
	if len(evidence) > 1000 {
		evidence = evidence[:1000]
	}
	sum := sha256.Sum256(body)
	return StepResult{
		Evidence: evidence, ArtifactRef: "url-sha256:" + hex.EncodeToString(sum[:]),
		Done: action.Parameters["done"] == "true", Tokens: int64(len(body) / 8),
	}, nil
}

func (e *WorkspaceExecutor) runCommand(ctx context.Context, action Action) (StepResult, error) {
	command := strings.TrimSpace(action.Parameters["command"])
	if command == "" {
		command = strings.TrimSpace(action.Target)
	}
	for _, arg := range strings.Fields(command) {
		if filepath.IsAbs(arg) || arg == ".." || strings.HasPrefix(arg, "../") || strings.Contains(arg, "/../") {
			return StepResult{}, fmt.Errorf("command argument %q escapes the workspace", arg)
		}
	}
	if len(e.CommandAllow) > 0 {
		allowed := false
		for _, prefix := range e.CommandAllow {
			if command == prefix || strings.HasPrefix(command, prefix+" ") {
				allowed = true
				break
			}
		}
		if !allowed {
			return StepResult{}, fmt.Errorf("command %q is outside the configured workspace boundary", command)
		}
	}
	parts := strings.Fields(command)
	if len(parts) == 0 {
		return StepResult{}, fmt.Errorf("empty command")
	}
	timeout := e.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	output, err := e.commands.Run(execCtx, e.Root, parts)
	text := string(output)
	if len(text) > 2000 {
		text = text[len(text)-2000:]
	}
	result := StepResult{Evidence: text, ArtifactRef: "command:" + command, Done: action.Parameters["done"] == "true"}
	if err != nil {
		return result, fmt.Errorf("command failed: %w: %s", err, text)
	}
	return result, nil
}
