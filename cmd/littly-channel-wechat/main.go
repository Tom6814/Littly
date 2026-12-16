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

	"github.com/tom6814/littly/plugins/channelwechat"
)

func main() {
	addr := flag.String("addr", env("LITTLY_WECHAT_CONNECTOR_ADDR", "127.0.0.1:18210"), "wechat connector listen address")
	plugin := flag.String("plugin", env("LITTLY_WECHAT_PLUGIN", "wechat-openilink"), "registered gateway plugin name")
	secret := flag.String("secret", os.Getenv("LITTLY_CHANNEL_PLUGIN_SECRET"), "shared gateway plugin secret")
	hubURL := flag.String("hub", os.Getenv("LITTLY_OPENILINK_HUB_URL"), "OpeniLink Hub base URL")
	apiKey := flag.String("api-key", os.Getenv("LITTLY_OPENILINK_CHANNEL_KEY"), "OpeniLink Hub channel API key")
	gatewayURL := flag.String("gateway", env("LITTLY_GATEWAY_URL", "http://127.0.0.1:18080"), "Littly gateway base URL")
	flag.Parse()

	connector := channelwechat.New(channelwechat.Config{Plugin: *plugin, Secret: *secret, HubURL: *hubURL, APIKey: *apiKey, GatewayURL: *gatewayURL})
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
			fmt.Fprintf(os.Stderr, "wechat upstream stopped: %v\n", err)
		}
	}()
	fmt.Fprintf(os.Stderr, "wechat connector listening on http://%s\n", *addr)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "serve wechat connector: %v\n", err)
		os.Exit(1)
	}
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
