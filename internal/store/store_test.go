package store

import (
	"context"
	"testing"
	"time"
)

func TestEchoMapAndQueue(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ctx := context.Background()

	started, err := s.EnsureStarted(ctx, "legacy_to_next", time.Unix(100, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.EnsureStarted(ctx, "legacy_to_next", time.Unix(200, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	if !again.Equal(started) {
		t.Fatal("started_at should be sticky")
	}

	if err := s.PutEchoMap(ctx, EchoMap{
		SourceEchoID: "src-1", TargetEchoID: "echo_abc", TargetVersion: 2, ContentHash: "h", SourceCreatedAt: 10,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetEchoMap(ctx, "src-1")
	if err != nil || got == nil || got.TargetEchoID != "echo_abc" {
		t.Fatalf("echo map = %+v err=%v", got, err)
	}

	if err := s.Enqueue(ctx, JobUpsert, "src-1"); err != nil {
		t.Fatal(err)
	}
	if err := s.Enqueue(ctx, JobDelete, "src-1"); err != nil {
		t.Fatal(err)
	}
	job, err := s.ClaimJob(ctx)
	if err != nil || job == nil {
		t.Fatalf("claim: %+v %v", job, err)
	}
	if job.Kind != JobDelete {
		t.Fatalf("coalesced kind = %s", job.Kind)
	}
	if err := s.FinishJob(ctx, job.ID, JobDone, ""); err != nil {
		t.Fatal(err)
	}
}
