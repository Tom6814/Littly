package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"

	"github.com/tom6814/littly/plugins/channelfake"
)

func main() {
	addr := flag.String("addr", env("LITTLY_FAKE_CHANNEL_ADDR", "127.0.0.1:18200"), "fake connector listen address")
	plugin := flag.String("plugin", env("LITTLY_FAKE_PLUGIN", "fake"), "registered plugin name")
	channel := flag.String("channel", env("LITTLY_FAKE_CHANNEL", "fake"), "semantic channel name")
	secret := flag.String("secret", os.Getenv("LITTLY_CHANNEL_PLUGIN_SECRET"), "shared gateway plugin secret")
	gatewayURL := flag.String("gateway", env("LITTLY_GATEWAY_URL", "http://127.0.0.1:18080"), "Littly gateway base URL")
	flag.Parse()

	connector := channelfake.New(*plugin, *channel, *secret, *gatewayURL)
	fmt.Fprintf(os.Stderr, "fake channel connector listening on http://%s channel=%s plugin=%s\n", *addr, *channel, *plugin)
	if err := http.ListenAndServe(*addr, connector.Handler()); err != nil {
		fmt.Fprintf(os.Stderr, "serve fake channel connector: %v\n", err)
		os.Exit(1)
	}
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
