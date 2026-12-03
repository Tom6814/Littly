// Package managedwork adapts Memoh's existing container workspace bridge to
// Littly's computer boundary. No container runtime or lifecycle is duplicated.
package managedwork

import (
	"context"
	"fmt"
	"io"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/felinics/memoh/internal/littly/workbench"
	"github.com/felinics/memoh/internal/workspace/bridge"
)

type Manager interface {
	EnsureBot(context.Context, string, string) error
	EnsureRunning(context.Context, string) error
	WaitForWorkspaceReady(context.Context, string) error
	NativeMCPClient(context.Context, string) (*bridge.Client, error)
}
type Backend struct {
	manager Manager
	resolve func(context.Context) (string, error)
	mu      sync.Mutex
	botID   string
	ready   bool
}

func New(manager Manager, resolve func(context.Context) (string, error)) *Backend {
	return &Backend{manager: manager, resolve: resolve}
}
func (*Backend) Mode() string { return "memoh-container" }

const root = "/data/littly"

func filePath(rel string) (string, error) {
	if strings.HasPrefix(rel, "/") || strings.ContainsAny(rel, "\\\x00") {
		return "", fmt.Errorf("workspace path must be relative")
	}
	for _, part := range strings.Split(rel, "/") {
		if part == ".." {
			return "", fmt.Errorf("workspace path traversal denied")
		}
	}
	return path.Join(root, rel), nil
}
func (b *Backend) client(ctx context.Context) (*bridge.Client, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.botID == "" {
		id, err := b.resolve(ctx)
		if err != nil {
			return nil, fmt.Errorf("resolve Littly workspace: %w", err)
		}
		b.botID = id
	}
	if !b.ready {
		if err := b.manager.EnsureBot(ctx, b.botID, ""); err != nil {
			return nil, fmt.Errorf("provision Littly workspace: %w", err)
		}
	}
	if err := b.manager.EnsureRunning(ctx, b.botID); err != nil {
		b.ready = false
		return nil, err
	}
	if !b.ready {
		if err := b.manager.WaitForWorkspaceReady(ctx, b.botID); err != nil {
			return nil, err
		}
	}
	client, err := b.manager.NativeMCPClient(ctx, b.botID)
	if err != nil {
		b.ready = false
		return nil, err
	}
	if !b.ready {
		for _, dir := range []string{"home/notes", "home/docs", "home/projects", "home/reading", "home/drafts", "home/assets", "home/inbox", "home/journal", "skills", "scripts"} {
			if err := client.Mkdir(ctx, path.Join(root, dir)); err != nil {
				return nil, err
			}
		}
		b.ready = true
	}
	return client, nil
}
func (b *Backend) List(ctx context.Context, rel string) ([]workbench.Entry, error) {
	target, err := filePath(rel)
	if err != nil {
		return nil, err
	}
	client, err := b.client(ctx)
	if err != nil {
		return nil, err
	}
	listing, err := client.ListDirBounded(ctx, target, false, 500)
	if err != nil {
		return nil, err
	}
	entries := []workbench.Entry{}
	for _, e := range listing {
		entries = append(entries, workbench.Entry{Name: path.Base(e.Path), IsDir: e.IsDir, Size: e.Size})
	}
	return entries, nil
}
func (b *Backend) Read(ctx context.Context, rel string, maxBytes int64) ([]byte, error) {
	target, err := filePath(rel)
	if err != nil {
		return nil, err
	}
	client, err := b.client(ctx)
	if err != nil {
		return nil, err
	}
	reader, err := client.ReadRaw(ctx, target)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	if maxBytes <= 0 || maxBytes > 8<<20 {
		maxBytes = 8 << 20
	}
	data, err := io.ReadAll(io.LimitReader(reader, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("workspace file exceeds %d bytes", maxBytes)
	}
	return data, nil
}
func (b *Backend) Write(ctx context.Context, rel string, data []byte) error {
	target, err := filePath(rel)
	if err != nil {
		return err
	}
	client, err := b.client(ctx)
	if err != nil {
		return err
	}
	if err := client.Mkdir(ctx, path.Dir(target)); err != nil {
		return err
	}
	return client.WriteFile(ctx, target, data)
}
func (b *Backend) Exec(ctx context.Context, command string, timeout time.Duration) (workbench.Result, error) {
	client, err := b.client(ctx)
	if err != nil {
		return workbench.Result{}, err
	}
	bounded, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result, err := client.Exec(bounded, command, root, int32(timeout/time.Second))
	if err != nil {
		return workbench.Result{}, err
	}
	return workbench.Result{Stdout: result.Stdout, Stderr: result.Stderr, ExitCode: result.ExitCode}, nil
}

// Prepare makes the existing host-managed workspace available before a native
// browser or skill provider attempts to use its bridge.
func (b *Backend) Prepare(ctx context.Context) error { _, err := b.client(ctx); return err }
