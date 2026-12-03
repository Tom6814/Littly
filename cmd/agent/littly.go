package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/fx"

	"github.com/felinics/memoh/internal/accounts"
	approval "github.com/felinics/memoh/internal/agent/decision/approval"
	agenttools "github.com/felinics/memoh/internal/agent/tool"
	"github.com/felinics/memoh/internal/bots"
	thread "github.com/felinics/memoh/internal/chat/thread"
	"github.com/felinics/memoh/internal/littly/app"
	"github.com/felinics/memoh/internal/littly/managedwork"
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/felinics/memoh/internal/server"
	"github.com/felinics/memoh/internal/settings"
	"github.com/felinics/memoh/internal/workspace"
)

// The product server always uses the host-managed computer. Standalone
// cmd/littly is the explicit local development mode; container failures never
// authorize execution on the server's filesystem or shell.
func provideLittlyHandler(log *slog.Logger, pool *pgxpool.Pool, manager *workspace.Manager, botService *bots.Service, accountService *accounts.Service, lc fx.Lifecycle, providers []agenttools.ToolProvider, decisions *approval.Service, threads *thread.Service, settingsService *settings.Service) server.Handler {
	var svc *app.Service
	var bindingMu sync.Mutex
	resolveBot := func(ctx context.Context) (string, error) {
		bindingMu.Lock()
		defer bindingMu.Unlock()
		if id := strings.TrimSpace(os.Getenv("LITTLY_WORKSPACE_BOT_ID")); id != "" {
			bot, err := botService.Get(ctx, id)
			if err != nil {
				return "", err
			}
			return bot.ID, nil
		}
		if id, ok := svc.Store().Snapshot().Meta["host.workspace_bot_id"].(string); ok && id != "" {
			bot, err := botService.Get(ctx, id)
			if err != nil {
				return "", err
			}
			return bot.ID, nil
		}
		owner := strings.TrimSpace(os.Getenv("LITTLY_WORKSPACE_OWNER_USER_ID"))
		if owner == "" {
			list, err := accountService.ListAccounts(ctx)
			if err != nil {
				return "", err
			}
			for _, a := range list {
				if a.Role == "admin" && a.IsActive {
					if owner != "" {
						return "", fmt.Errorf("multiple administrators: configure LITTLY_WORKSPACE_OWNER_USER_ID")
					}
					owner = a.ID
				}
			}
		}
		if owner == "" {
			return "", fmt.Errorf("create the server administrator before provisioning Littly's workspace")
		}
		const requestKey = "littly-home-v1"
		bot, found, err := botService.FindCreated(ctx, owner, requestKey)
		if err != nil {
			return "", err
		}
		if !found {
			suffix := strings.ReplaceAll(owner, "-", "")
			if len(suffix) > 8 {
				suffix = suffix[:8]
			}
			name := "littly-home-" + suffix
			bot, err = botService.Create(ctx, owner, bots.CreateBotRequest{Name: name, DisplayName: svc.Config().Person.Name, Metadata: map[string]any{"littly_workspace": true}, RequestKey: requestKey})
			if err != nil {
				return "", err
			}
		}
		if err := svc.Store().Mutate(func(st *store.State) error {
			if st.Meta == nil {
				st.Meta = map[string]any{}
			}
			st.Meta["host.workspace_bot_id"] = bot.ID
			return nil
		}); err != nil {
			return "", err
		}
		return bot.ID, nil
	}
	computer := managedwork.New(manager, resolveBot)
	var sessionMu sync.Mutex
	hostTools := managedwork.NewTools(providers, func(ctx context.Context) (agenttools.SessionContext, error) {
		sessionMu.Lock()
		defer sessionMu.Unlock()
		botID, err := resolveBot(ctx)
		if err != nil {
			return agenttools.SessionContext{}, err
		}
		bot, err := botService.Get(ctx, botID)
		if err != nil {
			return agenttools.SessionContext{}, err
		}
		sessionID, _ := svc.Store().Snapshot().Meta["host.capability_session_id"].(string)
		if sessionID != "" {
			existing, err := threads.Get(ctx, sessionID)
			if err != nil {
				return agenttools.SessionContext{}, err
			}
			if existing.BotID != botID {
				return agenttools.SessionContext{}, fmt.Errorf("host session workspace mismatch")
			}
		}
		if sessionID == "" {
			item, err := threads.Create(ctx, thread.CreateInput{BotID: botID, CreatedByUserID: bot.OwnerUserID, Type: "chat", SessionMode: "chat", RuntimeType: "native", Title: "Littly host capabilities", Metadata: map[string]any{"littly_capabilities": true}})
			if err != nil {
				return agenttools.SessionContext{}, err
			}
			sessionID = item.ID
			if err := svc.Store().Mutate(func(st *store.State) error { st.Meta["host.capability_session_id"] = sessionID; return nil }); err != nil {
				return agenttools.SessionContext{}, err
			}
		}
		return agenttools.SessionContext{BotID: botID, SessionID: sessionID, UserID: bot.OwnerUserID, ChannelIdentityID: bot.OwnerUserID, WorkdirPath: "/data/littly", WorkspaceTargetID: workspace.WorkspaceTargetNative}, nil
	}, decisions, func(ctx context.Context, session agenttools.SessionContext, group string) error {
		if err := computer.Prepare(ctx); err != nil {
			return err
		}
		if group == "browser" {
			current, err := settingsService.GetBot(ctx, session.BotID)
			if err != nil {
				return err
			}
			if !current.DisplayEnabled {
				enabled := true
				_, err = settingsService.UpsertBot(ctx, session.BotID, settings.UpsertRequest{DisplayEnabled: &enabled})
				return err
			}
		}
		return nil
	})
	var err error
	svc, err = app.New(log, app.WithPool(pool), app.WithWorkbench(computer), app.WithHostTools(hostTools))
	if err != nil {
		log.Error("littly: init failed; serving degraded panel", "err", err)
		return app.NewBrokenHandler(err)
	}
	lc.Append(fx.Hook{OnStop: func(context.Context) error { svc.Stop(); return nil }})
	return app.NewHandler(svc)
}
