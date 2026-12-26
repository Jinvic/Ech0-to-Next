package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Jinvic/ech0-to-next/internal/model"
	_ "modernc.org/sqlite"
)

const (
	JobUpsert = "upsert"
	JobDelete = "delete"

	JobPending = "pending"
	JobRunning = "running"
	JobDone    = "done"
	JobFailed  = "failed"

	DirectionLegacyToNext = "legacy_to_next"
	DirectionNextToLegacy = "next_to_legacy"
)

type Store struct {
	db        *sql.DB
	direction string
}

type EchoMap struct {
	LegacyEchoID    string
	NextEchoID      string
	NextVersion     int64
	ContentHash     string
	LegacyCreatedAt int64
	NextCreatedAt   int64
}

type FileMap struct {
	LegacyFileID string
	NextFileID   string
	Checksum     string
}

type Job struct {
	ID           int64
	Direction    string
	Kind         string
	OriginEchoID string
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
	if err := s.rejectLegacySchema(); err != nil {
		return err
	}
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS meta (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS echo_map (
  legacy_echo_id TEXT PRIMARY KEY,
  next_echo_id TEXT NOT NULL UNIQUE,
  next_version INTEGER NOT NULL,
  content_hash TEXT NOT NULL,
  legacy_created_at INTEGER NOT NULL,
  next_created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS file_map (
  legacy_file_id TEXT PRIMARY KEY,
  next_file_id TEXT NOT NULL UNIQUE,
  checksum TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS jobs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  direction TEXT NOT NULL,
  kind TEXT NOT NULL,
  origin_echo_id TEXT NOT NULL,
  status TEXT NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_jobs_pending_echo
  ON jobs(direction, origin_echo_id) WHERE status = 'pending';
`)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

func (s *Store) rejectLegacySchema() error {
	var name string
	err := s.db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'echo_map'`).Scan(&name)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect schema: %w", err)
	}
	rows, err := s.db.Query(`PRAGMA table_info(echo_map)`)
	if err != nil {
		return fmt.Errorf("inspect echo_map: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var col, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &col, &ctype, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if col == "source_echo_id" || col == "target_echo_id" {
			return fmt.Errorf("sync.db uses the 0.1 schema; rebuild the database before starting this version")
		}
	}
	return rows.Err()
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

func startedAtKey(direction string) string {
	return "started_at." + direction
}

func (s *Store) EnsureStarted(ctx context.Context, direction string, now time.Time) (time.Time, error) {
	storedDir, err := s.GetMeta(ctx, "direction")
	if err != nil {
		return time.Time{}, err
	}
	if storedDir != "" && storedDir != direction {
		if err := s.dropUnfinishedJobs(ctx); err != nil {
			return time.Time{}, err
		}
	}
	if storedDir != direction {
		if err := s.SetMeta(ctx, "direction", direction); err != nil {
			return time.Time{}, err
		}
	}
	s.direction = direction

	raw, err := s.GetMeta(ctx, startedAtKey(direction))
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
	if err := s.SetMeta(ctx, startedAtKey(direction), started.Format(time.RFC3339Nano)); err != nil {
		return time.Time{}, err
	}
	return started, nil
}

func (s *Store) dropUnfinishedJobs(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
DELETE FROM jobs WHERE status IN (?, ?, ?)`, JobPending, JobRunning, JobFailed)
	return err
}

func (s *Store) GetEchoMapByLegacy(ctx context.Context, legacyID string) (*EchoMap, error) {
	return s.scanEchoMap(ctx, `
SELECT legacy_echo_id, next_echo_id, next_version, content_hash, legacy_created_at, next_created_at
FROM echo_map WHERE legacy_echo_id = ?`, strings.TrimSpace(legacyID))
}

func (s *Store) GetEchoMapByNext(ctx context.Context, nextID string) (*EchoMap, error) {
	for _, alias := range model.NextEchoIDAliases(nextID) {
		got, err := s.scanEchoMap(ctx, `
SELECT legacy_echo_id, next_echo_id, next_version, content_hash, legacy_created_at, next_created_at
FROM echo_map WHERE next_echo_id = ?`, alias)
		if err != nil || got != nil {
			return got, err
		}
	}
	return nil, nil
}

func (s *Store) scanEchoMap(ctx context.Context, query, arg string) (*EchoMap, error) {
	row := s.db.QueryRowContext(ctx, query, arg)
	var m EchoMap
	if err := row.Scan(&m.LegacyEchoID, &m.NextEchoID, &m.NextVersion, &m.ContentHash, &m.LegacyCreatedAt, &m.NextCreatedAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &m, nil
}

func (s *Store) PutEchoMap(ctx context.Context, m EchoMap) error {
	m.LegacyEchoID = strings.TrimSpace(m.LegacyEchoID)
	m.NextEchoID = model.CanonicalNextEchoID(m.NextEchoID)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM echo_map WHERE legacy_echo_id = ? OR next_echo_id = ?`, m.LegacyEchoID, m.NextEchoID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO echo_map(legacy_echo_id, next_echo_id, next_version, content_hash, legacy_created_at, next_created_at)
VALUES(?, ?, ?, ?, ?, ?)`,
		m.LegacyEchoID, m.NextEchoID, m.NextVersion, m.ContentHash, m.LegacyCreatedAt, m.NextCreatedAt); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeleteEchoMapByLegacy(ctx context.Context, legacyID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM echo_map WHERE legacy_echo_id = ?`, strings.TrimSpace(legacyID))
	return err
}

func (s *Store) DeleteEchoMapByNext(ctx context.Context, nextID string) error {
	for _, alias := range model.NextEchoIDAliases(nextID) {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM echo_map WHERE next_echo_id = ?`, alias); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ListEchoMaps(ctx context.Context) ([]EchoMap, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT legacy_echo_id, next_echo_id, next_version, content_hash, legacy_created_at, next_created_at
FROM echo_map`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EchoMap
	for rows.Next() {
		var m EchoMap
		if err := rows.Scan(&m.LegacyEchoID, &m.NextEchoID, &m.NextVersion, &m.ContentHash, &m.LegacyCreatedAt, &m.NextCreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) GetFileMapByLegacy(ctx context.Context, legacyID string) (*FileMap, error) {
	return s.scanFileMap(ctx, `
SELECT legacy_file_id, next_file_id, checksum FROM file_map WHERE legacy_file_id = ?`, strings.TrimSpace(legacyID))
}

func (s *Store) GetFileMapByNext(ctx context.Context, nextID string) (*FileMap, error) {
	for _, alias := range model.NextFileIDAliases(nextID) {
		got, err := s.scanFileMap(ctx, `
SELECT legacy_file_id, next_file_id, checksum FROM file_map WHERE next_file_id = ?`, alias)
		if err != nil || got != nil {
			return got, err
		}
	}
	return nil, nil
}

func (s *Store) scanFileMap(ctx context.Context, query, arg string) (*FileMap, error) {
	row := s.db.QueryRowContext(ctx, query, arg)
	var m FileMap
	if err := row.Scan(&m.LegacyFileID, &m.NextFileID, &m.Checksum); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &m, nil
}

func (s *Store) PutFileMap(ctx context.Context, m FileMap) error {
	m.LegacyFileID = strings.TrimSpace(m.LegacyFileID)
	m.NextFileID = model.CanonicalNextFileID(m.NextFileID)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM file_map WHERE legacy_file_id = ? OR next_file_id = ?`, m.LegacyFileID, m.NextFileID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO file_map(legacy_file_id, next_file_id, checksum)
VALUES(?, ?, ?)`, m.LegacyFileID, m.NextFileID, m.Checksum); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Enqueue(ctx context.Context, kind, originEchoID string) error {
	if s.direction == "" {
		return fmt.Errorf("store direction is not set")
	}
	now := time.Now().UTC().Unix()
	_, err := s.db.ExecContext(ctx, `
INSERT INTO jobs(direction, kind, origin_echo_id, status, attempts, last_error, created_at, updated_at)
VALUES(?, ?, ?, ?, 0, '', ?, ?)
ON CONFLICT(direction, origin_echo_id) WHERE status = 'pending'
DO UPDATE SET kind = excluded.kind, updated_at = excluded.updated_at
`, s.direction, kind, originEchoID, JobPending, now, now)
	return err
}

func (s *Store) ClaimJob(ctx context.Context) (*Job, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(ctx, `
SELECT id, direction, kind, origin_echo_id, status, attempts, last_error
FROM jobs WHERE status = ? AND direction = ? ORDER BY id ASC LIMIT 1`, JobPending, s.direction)
	var job Job
	if err := row.Scan(&job.ID, &job.Direction, &job.Kind, &job.OriginEchoID, &job.Status, &job.Attempts, &job.LastError); err != nil {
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
UPDATE jobs
SET status = ?, updated_at = ?
WHERE id IN (
  SELECT id FROM (
    SELECT MAX(id) AS id
    FROM jobs
    WHERE status = ? AND attempts < ? AND direction = ?
      AND NOT EXISTS (
        SELECT 1 FROM jobs AS active
        WHERE active.direction = jobs.direction
          AND active.origin_echo_id = jobs.origin_echo_id
          AND active.status IN (?, ?)
      )
    GROUP BY origin_echo_id
  )
)`,
		JobPending, time.Now().UTC().Unix(),
		JobFailed, maxAttempts, s.direction,
		JobPending, JobRunning)
	return err
}

func (s *Store) RecoverRunning(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE jobs SET status = ?, updated_at = ? WHERE status = ? AND direction = ?`,
		JobPending, time.Now().UTC().Unix(), JobRunning, s.direction)
	return err
}
