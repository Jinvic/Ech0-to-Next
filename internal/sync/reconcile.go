package sync

import (
	"context"
	"log/slog"
	"time"

	"github.com/Jinvic/ech0-to-next/internal/model"
	"github.com/Jinvic/ech0-to-next/internal/store"
)

type Reconciler struct {
	Engine   *Engine
	Store    *store.Store
	Interval time.Duration
	Log      *slog.Logger
}

func (r *Reconciler) Run(ctx context.Context) {
	r.once(ctx)
	ticker := time.NewTicker(r.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.once(ctx)
		}
	}
}

func (r *Reconciler) once(ctx context.Context) {
	if err := r.reconcile(ctx); err != nil {
		r.log().Error("reconcile failed", "err", err)
	}
}

func (r *Reconciler) reconcile(ctx context.Context) error {
	started := r.Engine.StartedAt.Unix()

	recent, err := r.Engine.Source.ListCreatedSince(ctx, started)
	if err != nil {
		return err
	}
	for _, echo := range recent {
		if err := r.Store.Enqueue(ctx, store.JobUpsert, echo.ID); err != nil {
			return err
		}
	}

	mapped, err := r.Store.ListEchoMaps(ctx)
	if err != nil {
		return err
	}
	for _, m := range mapped {
		if err := r.Store.Enqueue(ctx, store.JobUpsert, m.SourceEchoID); err != nil {
			return err
		}
	}

	historical, err := r.Engine.Source.ListCreatedBefore(ctx, started)
	if err != nil {
		return err
	}
	for _, echo := range historical {
		existing, err := r.Store.GetEchoMap(ctx, echo.ID)
		if err != nil {
			return err
		}
		if existing != nil {
			continue
		}
		if err := r.probeHistorical(ctx, echo); err != nil {
			return err
		}
	}
	return r.Store.SetMeta(ctx, "last_reconcile_at", time.Now().UTC().Format(time.RFC3339))
}

func (r *Reconciler) probeHistorical(ctx context.Context, echo model.Echo) error {
	mapping, err := r.Engine.probeCapsule(ctx, echo.ID, echo.CreatedAt)
	if err != nil {
		return err
	}
	if mapping == nil {
		return nil
	}
	return r.Store.Enqueue(ctx, store.JobUpsert, echo.ID)
}

func (r *Reconciler) log() *slog.Logger {
	if r.Log != nil {
		return r.Log
	}
	return slog.Default()
}
