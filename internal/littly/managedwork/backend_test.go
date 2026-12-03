//go:build !windows

package managedwork

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/workspace/bridge"
	pb "github.com/felinics/memoh/internal/workspace/bridgepb"
	"github.com/felinics/memoh/internal/workspace/bridgesvc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

type fixtureManager struct {
	client     *bridge.Client
	failure    error
	provisions int
}

func (m *fixtureManager) EnsureBot(context.Context, string, string) error {
	m.provisions++
	return m.failure
}
func (m *fixtureManager) EnsureRunning(context.Context, string) error         { return m.failure }
func (m *fixtureManager) WaitForWorkspaceReady(context.Context, string) error { return m.failure }
func (m *fixtureManager) NativeMCPClient(context.Context, string) (*bridge.Client, error) {
	return m.client, m.failure
}

func realBridge(t *testing.T) *bridge.Client {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	pb.RegisterContainerServiceServer(server, bridgesvc.New(bridgesvc.Options{WorkspaceRoot: t.TempDir(), DataMount: "/data", DefaultWorkDir: "/data"}))
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///fixture", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	client := bridge.NewClientFromConn(conn)
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestManagedComputerUsesRealBridgeForFilesCommandsAndBinaryArtifacts(t *testing.T) {
	manager := &fixtureManager{client: realBridge(t)}
	computer := New(manager, func(context.Context) (string, error) { return "fixture-bot", nil })
	ctx := t.Context()
	if err := computer.Write(ctx, "home/projects/a.txt", []byte("before\n")); err != nil {
		t.Fatal(err)
	}
	result, err := computer.Exec(ctx, "printf after >> home/projects/a.txt", 5*time.Second)
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("command result=%+v err=%v", result, err)
	}
	data, err := computer.Read(ctx, "home/projects/a.txt", 1024)
	if err != nil || string(data) != "before\nafter" {
		t.Fatalf("read=%q err=%v", data, err)
	}
	binary := []byte{0, 1, 255, 0, 128}
	if err := computer.Write(ctx, "home/assets/binary.bin", binary); err != nil {
		t.Fatal(err)
	}
	read, err := computer.Read(ctx, "home/assets/binary.bin", 1024)
	if err != nil || string(read) != string(binary) {
		t.Fatalf("raw binary read=%v err=%v", read, err)
	}
	entries, err := computer.List(ctx, "home/projects")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name != "a.txt" {
		t.Fatalf("entries=%+v", entries)
	}
	if manager.provisions != 1 {
		t.Fatalf("workspace provisioned %d times", manager.provisions)
	}
	result, err = computer.Exec(ctx, "exit 7", 5*time.Second)
	if err != nil || result.ExitCode != 7 {
		t.Fatalf("exit code lost: %+v err=%v", result, err)
	}
	if _, err := computer.Read(ctx, "home/projects/a.txt", 1); err == nil {
		t.Fatal("read bypassed byte limit")
	}
	for _, rel := range []string{"../outside", "/etc/passwd", "home/../../outside", "home\\outside"} {
		if _, err := computer.Read(ctx, rel, 1024); err == nil {
			t.Errorf("invalid relative path accepted: %s", rel)
		}
	}
}
func TestManagedComputerFailureDoesNotFallback(t *testing.T) {
	computer := New(&fixtureManager{failure: errors.New("container runtime offline")}, func(context.Context) (string, error) { return "fixture", nil })
	_, err := computer.Exec(t.Context(), "printf must-not-run", time.Second)
	if err == nil || !strings.Contains(err.Error(), "offline") {
		t.Fatalf("managed failure hidden: %v", err)
	}
}
