// Package store persists spans in SQLite.
package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ceymard/trk/internal/match"
	"github.com/ceymard/trk/internal/span"
	"github.com/samber/oops"
	_ "modernc.org/sqlite"
)

// migrations[i] brings the schema from user_version i to i+1.
var migrations = []string{
	`
CREATE TABLE kinds (
  id   INTEGER PRIMARY KEY,
  name TEXT NOT NULL UNIQUE
);
INSERT INTO kinds VALUES (0,'none'),(1,'window'),(2,'idle'),(3,'personal');

CREATE TABLE programs (
  id       INTEGER PRIMARY KEY,
  app_id   TEXT NOT NULL,
  exe_path TEXT NOT NULL,
  UNIQUE (app_id, exe_path)
);

CREATE TABLE processes (
  id         INTEGER PRIMARY KEY,
  boot_id    TEXT NOT NULL,
  pid        INTEGER NOT NULL,
  start_time INTEGER NOT NULL,
  program_id INTEGER NOT NULL REFERENCES programs(id),
  cmdline    TEXT NOT NULL,
  UNIQUE (boot_id, pid, start_time)
);

CREATE TABLE spans (
  id         INTEGER PRIMARY KEY,
  start      INTEGER NOT NULL,
  duration   INTEGER NOT NULL,
  kind       INTEGER NOT NULL REFERENCES kinds(id),
  program_id INTEGER REFERENCES programs(id),
  process_id INTEGER REFERENCES processes(id),
  title      TEXT
);
CREATE INDEX spans_start ON spans(start);
`,
}

// Store is a handle on the database.
type Store struct {
	db     *sql.DB
	bootID string // process start times count from boot
}

// Open opens (creating if needed) the database at path and migrates it.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, oops.In("store").Wrapf(err, "create database directory")
	}
	dsn := "file:" + path +
		"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, oops.In("store").Wrapf(err, "open %s", path)
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		db.Close()
		return nil, oops.In("store").Wrapf(err, "read boot id")
	}
	s := &Store{db: db, bootID: strings.TrimSpace(string(boot))}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, oops.In("store").Wrapf(err, "migrate %s", path)
	}
	return s, nil
}

func (s *Store) migrate() error {
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return oops.Wrapf(err, "read schema version")
	}
	if v > len(migrations) {
		return oops.Errorf("database schema version %d is newer than this binary (%d)", v, len(migrations))
	}
	for ; v < len(migrations); v++ {
		tx, err := s.db.Begin()
		if err != nil {
			return oops.Wrapf(err, "begin migration %d", v+1)
		}
		if _, err := tx.Exec(migrations[v]); err != nil {
			tx.Rollback()
			return oops.Wrapf(err, "migration %d", v+1)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, v+1)); err != nil {
			tx.Rollback()
			return oops.Wrapf(err, "set schema version %d", v+1)
		}
		if err := tx.Commit(); err != nil {
			return oops.Wrapf(err, "commit migration %d", v+1)
		}
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// ProgramID returns the id of the (appID, exePath) program, creating it.
func (s *Store) ProgramID(appID, exePath string) (int64, error) {
	var id int64
	err := s.db.QueryRow(`
INSERT INTO programs (app_id, exe_path) VALUES (?, ?)
ON CONFLICT (app_id, exe_path) DO UPDATE SET app_id = excluded.app_id
RETURNING id`, appID, exePath).Scan(&id)
	return id, oops.In("store").With("app_id", appID).Wrapf(err, "upsert program")
}

// ProcessID returns the id of the (pid, startTime) process of the current
// boot, creating it.
func (s *Store) ProcessID(pid int, startTime int64, programID int64, cmdline string) (int64, error) {
	var id int64
	err := s.db.QueryRow(`
INSERT INTO processes (boot_id, pid, start_time, program_id, cmdline) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (boot_id, pid, start_time) DO UPDATE SET pid = excluded.pid
RETURNING id`, s.bootID, pid, startTime, programID, cmdline).Scan(&id)
	return id, oops.In("store").With("pid", pid).Wrapf(err, "upsert process")
}

// Row is a span as written to the database.
type Row struct {
	Start     time.Time
	Duration  int64 // seconds
	Kind      span.Kind
	ProgramID *int64
	ProcessID *int64
	Title     *string
}

// InsertSpan writes a span and returns its id.
func (s *Store) InsertSpan(r Row) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO spans (start, duration, kind, program_id, process_id, title) VALUES (?, ?, ?, ?, ?, ?)`,
		r.Start.Unix(), r.Duration, int(r.Kind), r.ProgramID, r.ProcessID, r.Title)
	if err != nil {
		return 0, oops.In("store").Wrapf(err, "insert span")
	}
	id, err := res.LastInsertId()
	return id, oops.In("store").Wrapf(err, "insert span id")
}

// SetDuration updates the duration (seconds) of a span.
func (s *Store) SetDuration(id, seconds int64) error {
	_, err := s.db.Exec(`UPDATE spans SET duration = ? WHERE id = ?`, seconds, id)
	return oops.In("store").With("span", id).Wrapf(err, "update span duration")
}

// DeleteSpan removes a span.
func (s *Store) DeleteSpan(id int64) error {
	_, err := s.db.Exec(`DELETE FROM spans WHERE id = ?`, id)
	return oops.In("store").With("span", id).Wrapf(err, "delete span")
}

// Spans returns spans overlapping [from, to), clipped to it, in chronological
// order, with times in the local zone.
func (s *Store) Spans(from, to time.Time) ([]span.Span, error) {
	rows, err := s.db.Query(`
SELECT s.start, s.duration, s.kind,
       COALESCE(p.app_id, ''), COALESCE(p.exe_path, ''),
       COALESCE(pr.cmdline, ''), COALESCE(s.title, '')
FROM spans s
LEFT JOIN programs p ON p.id = s.program_id
LEFT JOIN processes pr ON pr.id = s.process_id
WHERE s.start < ? AND s.start + s.duration > ?
ORDER BY s.start, s.id`, to.Unix(), from.Unix())
	if err != nil {
		return nil, oops.In("store").Wrapf(err, "query spans")
	}
	defer rows.Close()
	var out []span.Span
	for rows.Next() {
		var start, dur int64
		var kind int
		var sub match.Subject
		if err := rows.Scan(&start, &dur, &kind, &sub.AppID, &sub.ExePath, &sub.Cmdline, &sub.Title); err != nil {
			return nil, oops.In("store").Wrapf(err, "scan span")
		}
		b := time.Unix(start, 0)
		e := b.Add(time.Duration(dur) * time.Second)
		if b.Before(from) {
			b = from
		}
		if e.After(to) {
			e = to
		}
		out = append(out, span.Span{Start: b, Duration: e.Sub(b), Kind: span.Kind(kind), Subject: sub})
	}
	return out, oops.In("store").Wrapf(rows.Err(), "read spans")
}
