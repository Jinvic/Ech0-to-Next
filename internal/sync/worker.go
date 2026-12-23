package sync

import (
	"context"
	"log/slog"
	"time"

	"github.com/Jinvic/ech0-to-next/internal/store"
)

type Worker struct {
	Engine *Engine
	Store  *store.Store
	Log    *slog.Logger
}

func (w *Worker) Run(ctx context.Context) {
	if err := w.Store.RecoverRunning(ctx); err != nil {
		w.log().Error("recover running jobs", "err", err)
	}
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	requeue := time.NewTicker(15 * time.Second)
	defer requeue.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-requeue.C:
			if err := w.Store.RequeueFailed(ctx, 8); err != nil {
				w.log().Error("requeue failed jobs", "err", err)
			}
		case <-ticker.C:
			w.drain(ctx)
		}
	}
}

func (w *Worker) drain(ctx context.Context) {
	for {
		job, err := w.Store.ClaimJob(ctx)
		if err != nil {
			w.log().Error("claim job", "err", err)
			return
		}
		if job == nil {
			return
		}
		err = w.Engine.Handle(ctx, job.Kind, job.OriginEchoID)
		if err != nil {
			w.log().Error("job failed", "job_id", job.ID, "kind", job.Kind, "origin_echo_id", job.OriginEchoID, "err", err)
			_ = w.Store.FinishJob(ctx, job.ID, store.JobFailed, err.Error())
			continue
		}
		_ = w.Store.FinishJob(ctx, job.ID, store.JobDone, "")
	}
}

func (w *Worker) log() *slog.Logger {
	if w.Log != nil {
		return w.Log
	}
	return slog.Default()
}
