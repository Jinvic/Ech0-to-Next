package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Jinvic/ech0-to-next/internal/authcheck"
	"github.com/Jinvic/ech0-to-next/internal/config"
	"github.com/Jinvic/ech0-to-next/internal/httpapi"
	"github.com/Jinvic/ech0-to-next/internal/sink"
	legacysink "github.com/Jinvic/ech0-to-next/internal/sink/legacy"
	nextsink "github.com/Jinvic/ech0-to-next/internal/sink/next"
	"github.com/Jinvic/ech0-to-next/internal/source"
	"github.com/Jinvic/ech0-to-next/internal/source/legacy"
	nextsrc "github.com/Jinvic/ech0-to-next/internal/source/next"
	"github.com/Jinvic/ech0-to-next/internal/store"
	syncer "github.com/Jinvic/ech0-to-next/internal/sync"
	"github.com/Jinvic/ech0-to-next/internal/version"
)

func main() {
	configPath := flag.String("config", "config.yaml", "path to config file")
	showVersion := flag.Bool("version", false, "print version and exit")
	showVersionShort := flag.Bool("v", false, "print version and exit")
	flag.Parse()
	if *showVersion || *showVersionShort {
		fmt.Println(version.Version)
		return
	}

	log := newLogger("info")
	slog.SetDefault(log)
	log.Info("starting", "version", version.Version)

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Error("load config", "err", err)
		os.Exit(1)
	}
	log = newLogger(cfg.LogLevel)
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

	legacyClient := legacy.New(cfg.Legacy.BaseURL, cfg.Legacy.Token)
	legacyClient.SetLogger(log)
	nextClient := nextsink.New(cfg.Next.BaseURL, cfg.Next.Token)
	nextClient.SetLogger(log)
	checked, err := authcheck.Verify(ctx, cfg.Direction, legacyClient, nextClient)
	if err != nil {
		log.Error("token scope check", "err", err)
		os.Exit(1)
	}
	log.Info("token scopes ok",
		"legacy_user", checked.LegacyUsername,
		"next_user", checked.NextUsername,
		"next_audience", checked.NextAudience,
	)
	log.Info("instance versions",
		"legacy", lookupVersion(log, "legacy", func() (string, error) { return legacyClient.Version(ctx) }),
		"next", lookupVersion(log, "next", func() (string, error) { return nextClient.Version(ctx) }),
	)

	var src source.Source
	var dst sink.Sink
	secret := cfg.Legacy.WebhookSecret
	probeCapsule := true
	if cfg.Direction == config.DirectionNextToLegacy {
		nextSource := nextsrc.New(cfg.Next.BaseURL, cfg.Next.Token)
		nextSource.SetLogger(log)
		legacySink := legacysink.New(cfg.Legacy.BaseURL, cfg.Legacy.Token)
		legacySink.SetLogger(log)
		src = nextSource
		dst = legacySink
		secret = cfg.Next.WebhookSecret
		probeCapsule = false
	} else {
		src = legacyClient
		dst = nextClient
	}

	engine := &syncer.Engine{
		Source:       src,
		Sink:         dst,
		Store:        st,
		StartedAt:    started,
		Direction:    cfg.Direction,
		ProbeCapsule: probeCapsule,
		Log:          log,
	}
	worker := &syncer.Worker{Engine: engine, Store: st, Log: log}

	api := &httpapi.Server{
		Store:         st,
		Direction:     cfg.Direction,
		WebhookSecret: secret,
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

func lookupVersion(log *slog.Logger, name string, fetch func() (string, error)) string {
	version, err := fetch()
	if err != nil {
		log.Warn("instance version", "instance", name, "err", err)
		return "unknown"
	}
	return version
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
