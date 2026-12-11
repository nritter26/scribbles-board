// Package state stores report deduplication cursors in SQLite. It is the only
// persistent state the service owns; job and metric data stays in Scribbles and
// MLflow.
package state

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Store is a single-writer SQLite state store.
type Store struct {
	db *sql.DB
}

// Open creates the database and applies the schema.
func Open(path string) (*Store, error) {
	if path != ":memory:" {
		if dir := filepath.Dir(path); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create state directory: %w", err)
			}
		}
	}
	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("open state: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS meta (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS seen_jobs (
			job_id INTEGER PRIMARY KEY,
			last_status TEXT NOT NULL,
			reported_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS reports (
			report_key TEXT PRIMARY KEY,
			kind TEXT NOT NULL,
			claimed_at TEXT NOT NULL,
			sent_at TEXT,
			message_id INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS markers (
			marker_key TEXT PRIMARY KEY,
			claimed_at TEXT NOT NULL
		)`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("state schema: %w", err)
		}
	}
	return nil
}

// Close releases the database handle.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// Bootstrapped reports whether the service has already recorded its starting
// cursor. On the first run existing jobs must not be reported.
func (s *Store) Bootstrapped() (bool, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'bootstrapped'`).Scan(&v)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return v == "1", nil
}

// MarkBootstrapped records the initial cursor.
func (s *Store) MarkBootstrapped() error {
	_, err := s.db.Exec(`INSERT INTO meta(key, value) VALUES('bootstrapped', '1')
		ON CONFLICT(key) DO UPDATE SET value = '1'`)
	return err
}

// Seen returns the last recorded status for a job.
func (s *Store) Seen(jobID int64) (string, bool, error) {
	var status string
	err := s.db.QueryRow(`SELECT last_status FROM seen_jobs WHERE job_id = ?`, jobID).Scan(&status)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	return status, err == nil, err
}

// MarkSeen records a job status. reported distinguishes a job that produced a
// report from one merely observed during bootstrap.
func (s *Store) MarkSeen(jobID int64, status string, reported bool) error {
	reportedAt := ""
	if reported {
		reportedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	_, err := s.db.Exec(`INSERT INTO seen_jobs(job_id, last_status, reported_at)
		VALUES(?, ?, ?)
		ON CONFLICT(job_id) DO UPDATE SET last_status = excluded.last_status,
			reported_at = CASE WHEN excluded.reported_at <> '' THEN excluded.reported_at ELSE seen_jobs.reported_at END`,
		jobID, status, reportedAt)
	return err
}

// ClaimReport reserves a report key before delivery, preventing duplicates
// after a restart. It returns false when the key was already claimed.
func (s *Store) ClaimReport(key, kind string) (bool, error) {
	res, err := s.db.Exec(`INSERT OR IGNORE INTO reports(report_key, kind, claimed_at)
		VALUES(?, ?, ?)`, key, kind, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ReleaseReport removes a claim after a definite delivery failure.
func (s *Store) ReleaseReport(key string) error {
	_, err := s.db.Exec(`DELETE FROM reports WHERE report_key = ? AND sent_at IS NULL`, key)
	return err
}

// ReportSent records a successful delivery.
func (s *Store) ReportSent(key string, messageID int64) error {
	_, err := s.db.Exec(`UPDATE reports SET sent_at = ?, message_id = ? WHERE report_key = ?`,
		time.Now().UTC().Format(time.RFC3339Nano), messageID, key)
	return err
}

// WasSent reports whether a report key was already delivered.
func (s *Store) WasSent(key string) (bool, error) {
	var sent sql.NullString
	err := s.db.QueryRow(`SELECT sent_at FROM reports WHERE report_key = ?`, key).Scan(&sent)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return sent.Valid && strings.TrimSpace(sent.String) != "", nil
}

// ClaimMarker reserves a daily/group marker. It returns false when already set.
func (s *Store) ClaimMarker(key string) (bool, error) {
	res, err := s.db.Exec(`INSERT OR IGNORE INTO markers(marker_key, claimed_at) VALUES(?, ?)`,
		key, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ReleaseMarker removes a marker after a definite failure.
func (s *Store) ReleaseMarker(key string) error {
	_, err := s.db.Exec(`DELETE FROM markers WHERE marker_key = ?`, key)
	return err
}

// LastReportAt returns the newest successful report time.
func (s *Store) LastReportAt() (time.Time, error) {
	var v sql.NullString
	err := s.db.QueryRow(`SELECT MAX(sent_at) FROM reports WHERE sent_at IS NOT NULL`).Scan(&v)
	if err != nil || !v.Valid {
		return time.Time{}, err
	}
	t, err := time.Parse(time.RFC3339Nano, v.String)
	return t, err
}

// CountReports returns the number of successful reports.
func (s *Store) CountReports() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM reports WHERE sent_at IS NOT NULL`).Scan(&n)
	return n, err
}
