package sync

import (
	"context"
	"testing"
	"time"

	"github.com/Jinvic/ech0-to-next/internal/model"
	"github.com/Jinvic/ech0-to-next/internal/sink"
	"github.com/Jinvic/ech0-to-next/internal/store"
)

func TestReconcileEnqueuesRecentAndMapped(t *testing.T) {
	started := time.Unix(100, 0).UTC()
	src := &fakeSource{echoes: map[string]model.Echo{
		"new-1": {ID: "new-1", Content: "n", CreatedAt: 150},
		"old-1": {ID: "old-1", Content: "o", CreatedAt: 50},
	}}
	dst := newFakeSink()
	engine, st := newEngine(t, src, dst, started)
	recon := &Reconciler{Engine: engine, Store: st, Interval: time.Hour}
	if err := recon.reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	job, err := st.ClaimJob(context.Background())
	if err != nil || job == nil || job.SourceEchoID != "new-1" {
		t.Fatalf("job = %+v err=%v", job, err)
	}
}

func TestReconcileMapsCapsuleHistorical(t *testing.T) {
	started := time.Unix(100, 0).UTC()
	src := &fakeSource{echoes: map[string]model.Echo{
		"old-1": {ID: "old-1", Content: "o", CreatedAt: 50},
	}}
	dst := newFakeSink()
	capsuleID := model.CapsuleEchoID("old-1")
	dst.echoes[capsuleID] = sink.TargetEcho{ID: capsuleID, Version: 1}
	engine, st := newEngine(t, src, dst, started)
	recon := &Reconciler{Engine: engine, Store: st, Interval: time.Hour}
	if err := recon.reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	mapping, err := st.GetEchoMap(context.Background(), "old-1")
	if err != nil || mapping == nil {
		t.Fatalf("mapping = %+v err=%v", mapping, err)
	}
	job, err := st.ClaimJob(context.Background())
	if err != nil || job == nil || job.SourceEchoID != "old-1" || job.Kind != store.JobUpsert {
		t.Fatalf("job = %+v err=%v", job, err)
	}
}
