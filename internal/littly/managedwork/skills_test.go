package managedwork

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tools "github.com/felinics/memoh/internal/agent/tool"
	"github.com/felinics/memoh/internal/apps"
	"github.com/felinics/memoh/internal/supermarket"
	"github.com/felinics/memoh/internal/workspacedeps/catalog"
)

type skillRegistry struct{ apps.RegistryClient }

func (skillRegistry) FetchCurrentApp(context.Context, string, string) (supermarket.AppDescriptor, error) {
	return skillRelease(), nil
}
func (skillRegistry) FetchRelease(context.Context, string, string, string) (supermarket.AppDescriptor, error) {
	return skillRelease(), nil
}
func skillRelease() supermarket.AppDescriptor {
	return supermarket.AppDescriptor{AppSummary: supermarket.AppSummary{RegistryID: "owned-fixture", AppID: "notes"}, Revision: "fixed-release"}
}

type skillInstaller struct {
	tools.CapabilityApps
	dir   string
	calls int
}

func (s *skillInstaller) Install(_ context.Context, bot string, req apps.InstallRequest, _ apps.EventSink) (apps.OperationResult, error) {
	if bot != "littly-bot" || req.Revision != "fixed-release" {
		return apps.OperationResult{}, fmt.Errorf("installation scope changed")
	}
	s.calls++
	if err := os.WriteFile(filepath.Join(s.dir, "SKILL.md"), []byte("Use the persistent workspace notes folder. Fixture installed skill."), 0o600); err != nil {
		return apps.OperationResult{}, err
	}
	return apps.OperationResult{Installation: apps.Installation{ID: "installed-notes"}}, nil
}
func (*skillInstaller) Get(context.Context, string, string) (apps.Item, error) {
	return apps.Item{Installation: &apps.Installation{ID: "installed-notes", Status: apps.StatusInstalled}}, nil
}

func TestHostApprovedSkillInstallBecomesLoadableWithoutRestart(t *testing.T) {
	for _, allow := range []bool{true, false} {
		t.Run(fmt.Sprint(allow), func(t *testing.T) {
			log := slog.New(slog.NewTextHandler(io.Discard, nil))
			dir := t.TempDir()
			installer := &skillInstaller{dir: dir}
			decision := &nativeApproval{pending: make(chan struct{}, 1), decision: make(chan struct{})}
			provider := tools.NewCapabilityProvider(log, tools.CapabilityOptions{Apps: installer, Registry: skillRegistry{}, Catalog: &supermarket.Client{}, Approval: decision, Access: func(context.Context, string, string, bool) error { return nil }, FreezeDependencies: func(ctx context.Context) (context.Context, []catalog.Dependency, error) { return ctx, nil, nil }})
			skills := tools.NewSkillProvider(log, func(_ context.Context, bot string) (map[string]tools.SkillDetail, error) {
				if bot != "littly-bot" {
					return nil, fmt.Errorf("wrong workspace")
				}
				data, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
				if os.IsNotExist(err) {
					return map[string]tools.SkillDetail{}, nil
				}
				if err != nil {
					return nil, err
				}
				return map[string]tools.SkillDetail{"notes": {Description: "installed fixture", Content: string(data), Path: "/data/littly/skills/notes"}}, nil
			})
			adapter := NewTools([]tools.ToolProvider{provider, skills}, func(context.Context) (tools.SessionContext, error) {
				return tools.SessionContext{BotID: "littly-bot", SessionID: "littly-session", UserID: "owner-user", ChannelIdentityID: "owner-user"}, nil
			}, decision)
			done := make(chan string, 1)
			go func() {
				out, err := adapter.Execute(t.Context(), "app_manage", json.RawMessage(`{"action":"install","registry_id":"owned-fixture","app_id":"notes"}`), "interactive")
				if err != nil {
					done <- err.Error()
				} else {
					done <- out
				}
			}()
			select {
			case <-decision.pending:
			case <-time.After(3 * time.Second):
				t.Fatal("no skill-install approval")
			}
			if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); !os.IsNotExist(err) {
				t.Fatal("skill published before approval")
			}
			rows, err := adapter.Approvals(t.Context())
			if err != nil || len(rows) != 1 || rows[0].Input["revision"] != "fixed-release" {
				t.Fatalf("review lost approved release: %+v %v", rows, err)
			}
			if err := adapter.Resolve(t.Context(), "pending", allow); err != nil {
				t.Fatal(err)
			}
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("skill install did not settle")
			}
			listing, err := adapter.Execute(t.Context(), "host_runtime_tools", json.RawMessage(`{"group":"skills","action":"list"}`), "interactive")
			if err != nil {
				t.Fatal(err)
			}
			if !allow {
				if installer.calls != 0 || !strings.Contains(listing, `"available":false`) {
					t.Fatalf("denied skill became active: %s", listing)
				}
				return
			}
			if installer.calls != 1 || !strings.Contains(listing, "use_skill") {
				t.Fatalf("new skill not discovered: %s", listing)
			}
			output, err := adapter.Execute(t.Context(), "host_runtime_tools", json.RawMessage(`{"group":"skills","action":"call","tool":"use_skill","arguments":{"skillName":"notes","reason":"write notes"}}`), "interactive")
			if err != nil || !strings.Contains(output, "Fixture installed skill") {
				t.Fatalf("installed skill not loadable: %s %v", output, err)
			}
		})
	}
}
