package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestEchoMapAndQueue(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ctx := context.Background()

	started, err := s.EnsureStarted(ctx, DirectionLegacyToNext, time.Unix(100, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.EnsureStarted(ctx, DirectionLegacyToNext, time.Unix(200, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	if !again.Equal(started) {
		t.Fatal("started_at should be sticky")
	}

	if err := s.PutEchoMap(ctx, EchoMap{
		LegacyEchoID: "src-1", NextEchoID: "echo_abc", NextVersion: 2, ContentHash: "h", LegacyCreatedAt: 10, NextCreatedAt: 10,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetEchoMapByLegacy(ctx, "src-1")
	if err != nil || got == nil || got.NextEchoID != "echo_abc" {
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
	if job.Kind != JobDelete || job.OriginEchoID != "src-1" {
		t.Fatalf("coalesced job = %+v", job)
	}
	if err := s.FinishJob(ctx, job.ID, JobDone, ""); err != nil {
		t.Fatal(err)
	}
}

func TestDirectionSwitchKeepsStartedAtAndDropsJobs(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ctx := context.Background()

	forward, err := s.EnsureStarted(ctx, DirectionLegacyToNext, time.Unix(100, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutEchoMap(ctx, EchoMap{
		LegacyEchoID: "legacy-1", NextEchoID: "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa", NextVersion: 1, ContentHash: "h",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Enqueue(ctx, JobUpsert, "legacy-1"); err != nil {
		t.Fatal(err)
	}

	reverse, err := s.EnsureStarted(ctx, DirectionNextToLegacy, time.Unix(300, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	if reverse.Equal(forward) {
		t.Fatal("reverse started_at should be independent")
	}
	job, err := s.ClaimJob(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if job != nil {
		t.Fatalf("unfinished jobs should be dropped, got %+v", job)
	}
	got, err := s.GetEchoMapByNext(ctx, "echo_aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa")
	if err != nil || got == nil || got.LegacyEchoID != "legacy-1" {
		t.Fatalf("mapping after switch = %+v err=%v", got, err)
	}

	back, err := s.EnsureStarted(ctx, DirectionLegacyToNext, time.Unix(400, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	if !back.Equal(forward) {
		t.Fatal("forward started_at should survive a reverse run")
	}
}

func TestRequeueFailedCoalescesDuplicateJobs(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ctx := context.Background()
	if _, err := s.EnsureStarted(ctx, DirectionNextToLegacy, time.Unix(100, 0).UTC()); err != nil {
		t.Fatal(err)
	}

	failOnce := func() {
		t.Helper()
		if err := s.Enqueue(ctx, JobUpsert, "echo_abc"); err != nil {
			t.Fatal(err)
		}
		job, err := s.ClaimJob(ctx)
		if err != nil || job == nil {
			t.Fatalf("claim: %+v %v", job, err)
		}
		if err := s.FinishJob(ctx, job.ID, JobFailed, "decode next echo"); err != nil {
			t.Fatal(err)
		}
	}
	failOnce()
	failOnce()

	if err := s.RequeueFailed(ctx, 8); err != nil {
		t.Fatal(err)
	}
	job, err := s.ClaimJob(ctx)
	if err != nil || job == nil {
		t.Fatalf("requeued claim: %+v %v", job, err)
	}
	if job.OriginEchoID != "echo_abc" {
		t.Fatalf("requeued job = %+v", job)
	}
	extra, err := s.ClaimJob(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if extra != nil {
		t.Fatalf("expected one pending job, got %+v", extra)
	}
}

func TestRequeueFailedSkipsWhenPendingExists(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ctx := context.Background()
	if _, err := s.EnsureStarted(ctx, DirectionNextToLegacy, time.Unix(100, 0).UTC()); err != nil {
		t.Fatal(err)
	}

	if err := s.Enqueue(ctx, JobUpsert, "echo_abc"); err != nil {
		t.Fatal(err)
	}
	failed, err := s.ClaimJob(ctx)
	if err != nil || failed == nil {
		t.Fatalf("claim: %+v %v", failed, err)
	}
	if err := s.FinishJob(ctx, failed.ID, JobFailed, "decode next echo"); err != nil {
		t.Fatal(err)
	}
	if err := s.Enqueue(ctx, JobUpsert, "echo_abc"); err != nil {
		t.Fatal(err)
	}

	if err := s.RequeueFailed(ctx, 8); err != nil {
		t.Fatal(err)
	}
	job, err := s.ClaimJob(ctx)
	if err != nil || job == nil {
		t.Fatalf("pending claim: %+v %v", job, err)
	}
	if job.ID == failed.ID {
		t.Fatalf("failed job should stay failed while pending exists, got %+v", job)
	}
	extra, err := s.ClaimJob(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if extra != nil {
		t.Fatalf("expected one pending job, got %+v", extra)
	}
}

func TestOpenRejectsLegacySchema(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "sync.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE echo_map (source_echo_id TEXT PRIMARY KEY, target_echo_id TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	if _, err := Open(dir); err == nil {
		t.Fatal("expected 0.1 schema to be rejected")
	}
}
