package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/tom6814/littly/plugins/channelqq"
)

func main() {
	addr := flag.String("addr", env("LITTLY_QQ_CONNECTOR_ADDR", "127.0.0.1:18211"), "qq connector listen address")
	plugin := flag.String("plugin", env("LITTLY_QQ_PLUGIN", "qq-onebot"), "registered gateway plugin name")
	secret := flag.String("secret", os.Getenv("LITTLY_CHANNEL_PLUGIN_SECRET"), "shared gateway plugin secret")
	onebotURL := flag.String("onebot", os.Getenv("LITTLY_ONEBOT_WS_URL"), "OneBot v11 WebSocket URL")
	accessToken := flag.String("access-token", os.Getenv("LITTLY_ONEBOT_ACCESS_TOKEN"), "OneBot access token")
	gatewayURL := flag.String("gateway", env("LITTLY_GATEWAY_URL", "http://127.0.0.1:18080"), "Littly gateway base URL")
	flag.Parse()

	connector := channelqq.New(channelqq.Config{Plugin: *plugin, Secret: *secret, OneBotURL: *onebotURL, AccessToken: *accessToken, GatewayURL: *gatewayURL})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	server := &http.Server{Addr: *addr, Handler: connector.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	go func() {
		if err := connector.Run(ctx); err != nil && ctx.Err() == nil {
			fmt.Fprintf(os.Stderr, "qq upstream stopped: %v\n", err)
		}
	}()
	fmt.Fprintf(os.Stderr, "qq connector listening on http://%s\n", *addr)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "serve qq connector: %v\n", err)
		os.Exit(1)
	}
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
