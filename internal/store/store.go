package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

const (
	JobUpsert = "upsert"
	JobDelete = "delete"

	JobPending = "pending"
	JobRunning = "running"
	JobDone    = "done"
	JobFailed  = "failed"
)

type Store struct {
	db *sql.DB
}

type EchoMap struct {
	SourceEchoID    string
	TargetEchoID    string
	TargetVersion   int64
	ContentHash     string
	SourceCreatedAt int64
}

type FileMap struct {
	SourceFileID string
	TargetFileID string
	Checksum     string
}

type Job struct {
	ID           int64
	Kind         string
	SourceEchoID string
	Status       string
	Attempts     int
	LastError    string
}

func Open(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("mkdir data dir: %w", err)
	}
	dsn := filepath.Join(dataDir, "sync.db")
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS meta (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS echo_map (
  source_echo_id TEXT PRIMARY KEY,
  target_echo_id TEXT NOT NULL,
  target_version INTEGER NOT NULL,
  content_hash TEXT NOT NULL,
  source_created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS file_map (
  source_file_id TEXT PRIMARY KEY,
  target_file_id TEXT NOT NULL,
  checksum TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS jobs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  kind TEXT NOT NULL,
  source_echo_id TEXT NOT NULL,
  status TEXT NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_jobs_pending_echo
  ON jobs(source_echo_id) WHERE status = 'pending';
`)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

func (s *Store) GetMeta(ctx context.Context, key string) (string, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, key).Scan(&value)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return value, err
}

func (s *Store) SetMeta(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO meta(key, value) VALUES(?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value
`, key, value)
	return err
}

func (s *Store) EnsureStarted(ctx context.Context, direction string, now time.Time) (time.Time, error) {
	storedDir, err := s.GetMeta(ctx, "direction")
	if err != nil {
		return time.Time{}, err
	}
	if storedDir != "" && storedDir != direction {
		return time.Time{}, fmt.Errorf("store direction %q does not match config %q", storedDir, direction)
	}
	if storedDir == "" {
		if err := s.SetMeta(ctx, "direction", direction); err != nil {
			return time.Time{}, err
		}
	}
	raw, err := s.GetMeta(ctx, "started_at")
	if err != nil {
		return time.Time{}, err
	}
	if raw != "" {
		ts, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return time.Time{}, fmt.Errorf("parse started_at: %w", err)
		}
		return ts, nil
	}
	started := now.UTC()
	if err := s.SetMeta(ctx, "started_at", started.Format(time.RFC3339Nano)); err != nil {
		return time.Time{}, err
	}
	return started, nil
}

func (s *Store) GetEchoMap(ctx context.Context, sourceID string) (*EchoMap, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT source_echo_id, target_echo_id, target_version, content_hash, source_created_at
FROM echo_map WHERE source_echo_id = ?`, sourceID)
	var m EchoMap
	if err := row.Scan(&m.SourceEchoID, &m.TargetEchoID, &m.TargetVersion, &m.ContentHash, &m.SourceCreatedAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &m, nil
}

func (s *Store) PutEchoMap(ctx context.Context, m EchoMap) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO echo_map(source_echo_id, target_echo_id, target_version, content_hash, source_created_at)
VALUES(?, ?, ?, ?, ?)
ON CONFLICT(source_echo_id) DO UPDATE SET
  target_echo_id = excluded.target_echo_id,
  target_version = excluded.target_version,
  content_hash = excluded.content_hash,
  source_created_at = excluded.source_created_at
`, m.SourceEchoID, m.TargetEchoID, m.TargetVersion, m.ContentHash, m.SourceCreatedAt)
	return err
}

func (s *Store) DeleteEchoMap(ctx context.Context, sourceID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM echo_map WHERE source_echo_id = ?`, sourceID)
	return err
}

func (s *Store) ListEchoMaps(ctx context.Context) ([]EchoMap, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT source_echo_id, target_echo_id, target_version, content_hash, source_created_at
FROM echo_map`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EchoMap
	for rows.Next() {
		var m EchoMap
		if err := rows.Scan(&m.SourceEchoID, &m.TargetEchoID, &m.TargetVersion, &m.ContentHash, &m.SourceCreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) GetFileMap(ctx context.Context, sourceFileID string) (*FileMap, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT source_file_id, target_file_id, checksum FROM file_map WHERE source_file_id = ?`, sourceFileID)
	var m FileMap
	if err := row.Scan(&m.SourceFileID, &m.TargetFileID, &m.Checksum); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &m, nil
}

func (s *Store) PutFileMap(ctx context.Context, m FileMap) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO file_map(source_file_id, target_file_id, checksum)
VALUES(?, ?, ?)
ON CONFLICT(source_file_id) DO UPDATE SET
  target_file_id = excluded.target_file_id,
  checksum = excluded.checksum
`, m.SourceFileID, m.TargetFileID, m.Checksum)
	return err
}

func (s *Store) Enqueue(ctx context.Context, kind, sourceEchoID string) error {
	now := time.Now().UTC().Unix()
	_, err := s.db.ExecContext(ctx, `
INSERT INTO jobs(kind, source_echo_id, status, attempts, last_error, created_at, updated_at)
VALUES(?, ?, ?, 0, '', ?, ?)
ON CONFLICT(source_echo_id) WHERE status = 'pending'
DO UPDATE SET kind = excluded.kind, updated_at = excluded.updated_at
`, kind, sourceEchoID, JobPending, now, now)
	return err
}

func (s *Store) ClaimJob(ctx context.Context) (*Job, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(ctx, `
SELECT id, kind, source_echo_id, status, attempts, last_error
FROM jobs WHERE status = ? ORDER BY id ASC LIMIT 1`, JobPending)
	var job Job
	if err := row.Scan(&job.ID, &job.Kind, &job.SourceEchoID, &job.Status, &job.Attempts, &job.LastError); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	now := time.Now().UTC().Unix()
	if _, err := tx.ExecContext(ctx, `
UPDATE jobs SET status = ?, attempts = attempts + 1, updated_at = ? WHERE id = ?`,
		JobRunning, now, job.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	job.Status = JobRunning
	job.Attempts++
	return &job, nil
}

func (s *Store) FinishJob(ctx context.Context, id int64, status, lastError string) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE jobs SET status = ?, last_error = ?, updated_at = ? WHERE id = ?`,
		status, lastError, time.Now().UTC().Unix(), id)
	return err
}

func (s *Store) RequeueFailed(ctx context.Context, maxAttempts int) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE jobs SET status = ?, updated_at = ?
WHERE status = ? AND attempts < ?`,
		JobPending, time.Now().UTC().Unix(), JobFailed, maxAttempts)
	return err
}

func (s *Store) RecoverRunning(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE jobs SET status = ?, updated_at = ? WHERE status = ?`,
		JobPending, time.Now().UTC().Unix(), JobRunning)
	return err
}
