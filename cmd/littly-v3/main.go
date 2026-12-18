// Command littly-v3 is the minimal local runtime for the v3 domain core.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/config"
	"github.com/tom6814/littly/internal/littly/gateway"
	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/life"
	"github.com/tom6814/littly/internal/littly/llm"
	"github.com/tom6814/littly/internal/littly/server"
)

func isLoopbackListenAddr(addr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil || host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

type stdoutChannel struct{}

func (stdoutChannel) Send(ctx context.Context, msg brain.OutboundMessage) (brain.DeliveryReceipt, error) {
	fmt.Printf("Littly: %s\n", msg.Body)
	return brain.DeliveryReceipt{State: brain.ChannelDeliverySent, ReceivedAt: time.Now().UTC()}, nil
}

func main() {
	dataDir := flag.String("data", envDefault("LITTLY_V3_DATA", ".littly-v3"), "v3 data directory")
	person := flag.String("person", "owner", "local person id")
	dream := flag.Bool("dream", false, "run one dream consolidation batch")
	growth := flag.Bool("growth", false, "run one reflective growth pass")
	serve := flag.Bool("serve", false, "serve local HTTP API")
	addr := flag.String("addr", envDefault("LITTLY_V3_ADDR", "127.0.0.1:18081"), "local HTTP listen address")
	postgresDSN := flag.String("postgres-dsn", os.Getenv("LITTLY_V3_POSTGRES_DSN"), "PostgreSQL DSN for v3 source events; empty uses local SQLite")
	timeZone := flag.String("timezone", os.Getenv("LITTLY_V3_TIMEZONE"), "IANA timezone for quiet hours/dream windows; empty uses host local time")
	backgroundBudget := flag.Int64("background-token-budget", envInt64("LITTLY_V3_BACKGROUND_TOKEN_BUDGET", 100000), "daily token budget for background life work")
	proactivePerDay := flag.Int("proactive-per-day", int(envInt64("LITTLY_V3_PROACTIVE_PER_DAY", 0)), "optional maximum delivered proactive interruptions per day; 0 means no fixed cap")
	traceRetentionDays := flag.Int("trace-retention-days", int(envInt64("LITTLY_V3_TRACE_RETENTION_DAYS", 30)), "days to retain controlled reasoning/harness traces; negative keeps them indefinitely")
	ownerToken := flag.String("owner-token", os.Getenv("LITTLY_V3_OWNER_TOKEN"), "owner bearer token for the local API")
	webhookURL := flag.String("webhook-url", os.Getenv("LITTLY_V3_WEBHOOK_URL"), "generic outbound webhook URL for non-local channels")
	webhookSecret := flag.String("webhook-secret", os.Getenv("LITTLY_V3_WEBHOOK_SECRET"), "optional HMAC secret for outbound webhook delivery")
	channelPluginsPath := flag.String("channel-plugins", os.Getenv("LITTLY_V3_CHANNEL_PLUGINS"), "JSON registry for external channel connector plugins")
	growthModelName := flag.String("growth-model", os.Getenv("LITTLY_GROWTH_MODEL"), "optional separate model for long-horizon Growth; empty uses the main Brain")
	flag.Parse()

	tokenStore := server.NewOwnerTokenStore(*dataDir)
	resolvedOwnerToken := strings.TrimSpace(*ownerToken)
	if resolvedOwnerToken == "" {
		if savedToken, err := tokenStore.Load(); err == nil {
			resolvedOwnerToken = savedToken
		}
	}
	if *serve && resolvedOwnerToken == "" {
		if !isLoopbackListenAddr(*addr) {
			fmt.Fprintf(os.Stderr, "refusing to serve an unauthenticated API on non-loopback address %s; set -owner-token or LITTLY_V3_OWNER_TOKEN\n", *addr)
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, "notice: owner token is not configured; first-run completion will generate one in the protected data directory")
	}

	format := envDefault("LITTLY_FORMAT", "openai")
	baseURL := os.Getenv("LITTLY_BASE_URL")
	modelName := envDefault("LITTLY_MODEL", "deepseek-flash")
	thinking := envDefault("LITTLY_THINKING", "enabled")
	reasoningEffort := envDefault("LITTLY_REASONING_EFFORT", "high")
	streamMode := envDefault("LITTLY_STREAM", "auto")

	var initialModel brain.ChatModel
	client, err := llm.New(config.Brain{
		Format: format, BaseURL: baseURL, Model: modelName, TimeoutSeconds: 90,
		Thinking: thinking, ReasoningEffort: reasoningEffort, Stream: streamMode,
	})
	if err != nil {
		if !*serve {
			fmt.Fprintf(os.Stderr, "configure model: %v\n", err)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stderr, "notice: model not configured yet (%v); starting in first-run onboarding mode\n", err)
	} else {
		initialModel = server.LLMAdapter{Client: client}
	}
	modelSwap := server.NewSwappableModel(initialModel)
	var model brain.ChatModel = modelSwap
	growthSwap := server.NewSwappableModel(initialModel)
	var growthModel brain.ChatModel = growthSwap
	if strings.TrimSpace(*growthModelName) != "" {
		growthFormat := envDefault("LITTLY_GROWTH_FORMAT", format)
		growthBaseURL := envDefault("LITTLY_GROWTH_BASE_URL", baseURL)
		growthClient, err := llm.New(config.Brain{
			Format: growthFormat, BaseURL: growthBaseURL, Model: *growthModelName, APIKey: os.Getenv("LITTLY_GROWTH_API_KEY"), TimeoutSeconds: 90,
			Thinking: thinking, ReasoningEffort: reasoningEffort, Stream: streamMode,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "configure growth model: %v\n", err)
			os.Exit(1)
		}
		growthSwap.Swap(server.LLMAdapter{Client: growthClient})
	}
	var channel brain.Channel = stdoutChannel{}
	if *serve {
		localChannel := server.NewLocalChannel(kernel.RealClock{})
		router := gateway.NewRouter(localChannel, kernel.RealClock{})
		if strings.TrimSpace(*channelPluginsPath) == "" {
			*channelPluginsPath = filepath.Join(*dataDir, "channel-plugins.json")
		}
		var pluginConfigs []gateway.PluginConfig
		if _, statErr := os.Stat(*channelPluginsPath); statErr == nil {
			loadedPlugins, loadErr := gateway.LoadPluginsFile(*channelPluginsPath)
			if loadErr != nil {
				fmt.Fprintf(os.Stderr, "load channel plugins: %v\n", loadErr)
				os.Exit(1)
			}
			pluginConfigs = loadedPlugins
		} else if !os.IsNotExist(statErr) {
			fmt.Fprintf(os.Stderr, "stat channel plugins: %v\n", statErr)
			os.Exit(1)
		}
		for _, plugin := range pluginConfigs {
			if err := router.RegisterPlugin(plugin); err != nil {
				fmt.Fprintf(os.Stderr, "configure channel plugin: %v\n", err)
				os.Exit(1)
			}
		}
		// Keep the legacy single-webhook configuration as one wildcard connector.
		// New deployments should register named per-channel plugins instead.
		legacyInRegistry := false
		for _, plugin := range pluginConfigs {
			if plugin.Name == "legacy-webhook" {
				legacyInRegistry = true
				break
			}
		}
		if strings.TrimSpace(*webhookURL) != "" && !legacyInRegistry {
			if err := router.RegisterPlugin(gateway.PluginConfig{
				Name: "legacy-webhook", DisplayName: "Generic Webhook", Channels: []string{"*"},
				URL: *webhookURL, Secret: *webhookSecret, Timeout: 10 * time.Second,
				Capabilities: brain.ChannelCapabilities{Text: true, Reply: true},
			}); err != nil {
				fmt.Fprintf(os.Stderr, "configure webhook connector: %v\n", err)
				os.Exit(1)
			}
		}
		channel = router
	}
	runtime, err := server.OpenRuntime(server.RuntimeConfig{
		DataDir: *dataDir, PostgresDSN: *postgresDSN, TimeZone: *timeZone, BackgroundTokenBudget: *backgroundBudget, ProactivePerDay: *proactivePerDay, TraceRetentionDays: *traceRetentionDays,
		Identity: brain.StaticIdentity{
			Name: "Littly", Nature: "一个连续存在的数字人",
			Values:     []string{"珍惜真实的关系", "诚实面对不知道和做不到"},
			Expression: []string{"说话自然、克制、具体"},
		},
	}, model, channel, kernel.RealClock{})
	if err != nil {
		fmt.Fprintf(os.Stderr, "open runtime: %v\n", err)
		os.Exit(1)
	}
	defer runtime.Close()
	ctx := context.Background()
	if *serve {
		setupMgr := server.NewSetupManager(*dataDir, runtime, modelSwap, growthSwap, server.StoredModelConfig{
			Format:          format,
			BaseURL:         baseURL,
			Model:           modelName,
			Thinking:        thinking,
			ReasoningEffort: reasoningEffort,
			Stream:          streamMode,
			TimeoutSeconds:  90,
		})
		api := server.NewAPI(runtime, model, resolvedOwnerToken).
			WithGrowthModel(growthModel).
			WithWebhookSecret(*webhookSecret).
			WithSetupManager(setupMgr).
			WithOwnerTokenStore(tokenStore).
			WithChannelPluginStore(*channelPluginsPath)
		if err := api.ReconcileChannelPluginContacts(ctx); err != nil {
			// Channel contacts are a repairable projection of optional social
			// places; a mismatch must not make her whole local life unavailable.
			fmt.Fprintf(os.Stderr, "reconcile channel card contacts: %v (continuing without replaying projection)\n", err)
		}
		server := &http.Server{Addr: *addr, Handler: api.Handler()}
		signalCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		go func() {
			<-signalCtx.Done()
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = server.Shutdown(shutdownCtx)
		}()
		go func() {
			ticker := time.NewTicker(time.Minute)
			defer ticker.Stop()
			for {
				select {
				case <-signalCtx.Done():
					return
				case <-ticker.C:
					_, _ = runtime.Outbox.DeliverPending(signalCtx, "littly", 20)
					_, _ = runtime.TickLife(signalCtx)
					_, _, _ = runtime.RunDreamIfDue(signalCtx, model)
					_, _, _ = runtime.RunGrowthIfDue(signalCtx, growthModel)
				}
			}
		}()
		fmt.Printf("Littly v3 API listening on http://%s\n", *addr)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "serve: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if *dream {
		result, err := runtime.RunDream(ctx, model, life.DreamRequest{InstanceID: "littly"})
		if err != nil {
			fmt.Fprintf(os.Stderr, "dream failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("dream: memories=%d diary=%t whisper=%t until=%d\n", len(result.MemoryIDs), result.DiaryEventID != "", result.WhisperEventID != "", result.UntilChangeSeq)
		return
	}
	if *growth {
		result, err := runtime.RunGrowth(ctx, growthModel, life.GrowthRequest{InstanceID: "littly"})
		if err != nil {
			fmt.Fprintf(os.Stderr, "growth failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("growth %s proposal: %s\n", result.Proposal.Outcome, result.Proposal.ID)
		return
	}

	fmt.Println("Littly v3 local chat. Ctrl-D to exit.")
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	fmt.Print("> ")
	for scanner.Scan() {
		text := strings.TrimSpace(scanner.Text())
		if text != "" {
			_, err := runtime.HandleMessage(ctx, brain.IncomingMessage{
				RequestKey: kernel.NewCorrelationID(), ConversationID: "local", ConversationType: "private",
				Channel: "cli", ActorID: *person, PeerID: *person, Content: text,
			})
			if err != nil {
				fmt.Fprintf(os.Stderr, "turn failed: %v\n", err)
			}
		}
		fmt.Print("> ")
	}
}

func envInt64(name string, fallback int64) int64 {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return fallback
	}
	return parsed
}

func envDefault(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}
