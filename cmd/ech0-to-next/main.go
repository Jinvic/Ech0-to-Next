package main

import (
	"context"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Jinvic/ech0-to-next/internal/authcheck"
	"github.com/Jinvic/ech0-to-next/internal/config"
	"github.com/Jinvic/ech0-to-next/internal/httpapi"
	"github.com/Jinvic/ech0-to-next/internal/sink/next"
	"github.com/Jinvic/ech0-to-next/internal/source/legacy"
	"github.com/Jinvic/ech0-to-next/internal/store"
	syncer "github.com/Jinvic/ech0-to-next/internal/sync"
)

func main() {
	configPath := flag.String("config", "config.yaml", "path to config file")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		slog.Error("load config", "err", err)
		os.Exit(1)
	}
	log := newLogger(cfg.LogLevel)
	slog.SetDefault(log)

	st, err := store.Open(cfg.DataDir)
	if err != nil {
		log.Error("open store", "err", err)
		os.Exit(1)
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	started, err := st.EnsureStarted(ctx, cfg.Direction, time.Now().UTC())
	if err != nil {
		log.Error("init store", "err", err)
		os.Exit(1)
	}

	sourceClient := legacy.New(cfg.Legacy.BaseURL, cfg.Legacy.Token)
	sourceClient.SetLogger(log)
	sinkClient := next.New(cfg.Next.BaseURL, cfg.Next.Token)
	sinkClient.SetLogger(log)
	checked, err := authcheck.Verify(ctx, sourceClient, sinkClient)
	if err != nil {
		log.Error("token scope check", "err", err)
		os.Exit(1)
	}
	log.Info("token scopes ok",
		"legacy_user", checked.LegacyUsername,
		"next_user", checked.NextUsername,
		"next_audience", checked.NextAudience,
	)
	engine := &syncer.Engine{
		Source:    sourceClient,
		Sink:      sinkClient,
		Store:     st,
		StartedAt: started,
		Log:       log,
	}
	worker := &syncer.Worker{Engine: engine, Store: st, Log: log}

	api := &httpapi.Server{
		Store:         st,
		WebhookSecret: cfg.Legacy.WebhookSecret,
		MaxSkew:       cfg.WebhookMaxSkew,
		Log:           log,
	}
	srv := &http.Server{Addr: cfg.Listen, Handler: api.Handler()}

	go worker.Run(ctx)
	go func() {
		log.Info("listening", "addr", cfg.Listen, "direction", cfg.Direction, "started_at", started)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("http server", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}

func newLogger(level string) *slog.Logger {
	var lv slog.Level
	switch level {
	case "debug":
		lv = slog.LevelDebug
	case "warn":
		lv = slog.LevelWarn
	case "error":
		lv = slog.LevelError
	default:
		lv = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: lv}))
}
