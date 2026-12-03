// Command littly runs the same core handlers in an isolated local development
// instance. It defaults to loopback and requires the same owner authentication.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/felinics/memoh/internal/littly/app"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/labstack/echo/v4"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	// Optional: run against a shared Postgres. Without a DSN the state is the
	// JSON file next to the data directory, which is what the development
	// instance uses. With one, the same handlers keep their state in the same
	// tables the rest of Memoh uses.
	var opts []app.Option
	if dsn := strings.TrimSpace(os.Getenv("LITTLY_POSTGRES_DSN")); dsn != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		p, err := pgxpool.New(ctx, dsn)
		cancel()
		if err != nil {
			log.Error("connect postgres", "err", err)
			os.Exit(1)
		}
		opts = append(opts, app.WithPool(p))
		defer p.Close()
	}
	svc, err := app.New(log, opts...)
	if err != nil {
		log.Error("initialize littly", "err", err)
		os.Exit(1)
	}
	e := echo.New()
	e.HideBanner = true
	app.NewHandler(svc).Register(e)
	e.GET("/", func(c echo.Context) error { return c.Redirect(302, "/littly/") })
	addr := os.Getenv("LITTLY_ADDR")
	if addr == "" {
		addr = "127.0.0.1:18080"
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go func() {
		<-ctx.Done()
		stop, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_ = e.Shutdown(stop)
		svc.Stop()
	}()
	if err := e.Start(addr); err != nil && ctx.Err() == nil {
		log.Error("serve", "err", err)
		os.Exit(1)
	}
}
