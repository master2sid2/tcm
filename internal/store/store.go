// Package store persists TCM state in SQLite (pure Go driver, no CGO).
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// ErrNotFound is returned when a requested record does not exist.
var ErrNotFound = errors.New("not found")

// ErrConflict is returned when a unique constraint is violated.
var ErrConflict = errors.New("already exists")

// Store wraps the database handle.
type Store struct {
	db *sql.DB
}

// Open opens (and migrates) the database at path.
func Open(ctx context.Context, path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite allows a single writer; one connection keeps things simple and avoids SQLITE_BUSY.
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

var migrations = []string{
	`CREATE TABLE users (
		id            INTEGER PRIMARY KEY AUTOINCREMENT,
		username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
		password_hash TEXT NOT NULL,
		role          TEXT NOT NULL,
		disabled      INTEGER NOT NULL DEFAULT 0,
		created_at    TIMESTAMP NOT NULL,
		updated_at    TIMESTAMP NOT NULL,
		last_login_at TIMESTAMP
	);
	CREATE TABLE sessions (
		token_hash TEXT PRIMARY KEY,
		user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		created_at TIMESTAMP NOT NULL,
		expires_at TIMESTAMP NOT NULL,
		ip         TEXT NOT NULL DEFAULT '',
		user_agent TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE kv (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);
	CREATE TABLE servers (
		id               INTEGER PRIMARY KEY AUTOINCREMENT,
		name             TEXT NOT NULL UNIQUE COLLATE NOCASE,
		slug             TEXT NOT NULL UNIQUE,
		api_url          TEXT NOT NULL,
		auth_type        TEXT NOT NULL DEFAULT 'none',
		auth_username    TEXT NOT NULL DEFAULT '',
		auth_password    TEXT NOT NULL DEFAULT '',
		auth_token       TEXT NOT NULL DEFAULT '',
		api_skip_verify  INTEGER NOT NULL DEFAULT 0,
		upstream_host    TEXT NOT NULL DEFAULT '',
		upstream_mode    TEXT NOT NULL DEFAULT 'auto',
		upstream_scheme  TEXT NOT NULL DEFAULT 'http',
		upstream_port    INTEGER NOT NULL DEFAULT 80,
		upstream_verify  INTEGER NOT NULL DEFAULT 0,
		auto_publish     INTEGER NOT NULL DEFAULT 1,
		providers        TEXT NOT NULL DEFAULT '[]',
		exclude          TEXT NOT NULL DEFAULT '[]',
		enabled          INTEGER NOT NULL DEFAULT 1,
		notes            TEXT NOT NULL DEFAULT '',
		created_at       TIMESTAMP NOT NULL,
		updated_at       TIMESTAMP NOT NULL,
		last_sync_at     TIMESTAMP,
		last_ok_at       TIMESTAMP,
		last_error       TEXT NOT NULL DEFAULT '',
		traefik_version  TEXT NOT NULL DEFAULT '',
		entrypoints      TEXT NOT NULL DEFAULT '[]'
	);
	CREATE TABLE routes (
		id               INTEGER PRIMARY KEY AUTOINCREMENT,
		server_id        INTEGER REFERENCES servers(id) ON DELETE CASCADE,
		source           TEXT NOT NULL,
		source_name      TEXT NOT NULL DEFAULT '',
		name             TEXT NOT NULL DEFAULT '',
		enabled          INTEGER NOT NULL DEFAULT 1,
		missing          INTEGER NOT NULL DEFAULT 0,
		app_status       TEXT NOT NULL DEFAULT '',
		rule             TEXT NOT NULL DEFAULT '',
		rule_syntax      TEXT NOT NULL DEFAULT '',
		rule_override    TEXT NOT NULL DEFAULT '',
		priority         INTEGER NOT NULL DEFAULT 0,
		app_entrypoints  TEXT NOT NULL DEFAULT '[]',
		app_tls          TEXT NOT NULL DEFAULT 'null',
		app_middlewares  TEXT NOT NULL DEFAULT '[]',
		app_service      TEXT NOT NULL DEFAULT '',
		tls_mode         TEXT NOT NULL DEFAULT 'auto',
		cert_mode        TEXT NOT NULL DEFAULT 'auto',
		cert_resolver    TEXT NOT NULL DEFAULT '',
		redirect         TEXT NOT NULL DEFAULT 'auto',
		mw_mode          TEXT NOT NULL DEFAULT 'inherit',
		mw_disabled      TEXT NOT NULL DEFAULT '[]',
		mw_extra         TEXT NOT NULL DEFAULT '[]',
		upstreams        TEXT NOT NULL DEFAULT '[]',
		pass_host_header INTEGER NOT NULL DEFAULT 1,
		notes            TEXT NOT NULL DEFAULT '',
		created_at       TIMESTAMP NOT NULL,
		updated_at       TIMESTAMP NOT NULL,
		last_seen_at     TIMESTAMP
	);
	CREATE UNIQUE INDEX routes_discovered_uq ON routes(server_id, source_name) WHERE source = 'discovered';
	CREATE UNIQUE INDEX routes_manual_name_uq ON routes(name) WHERE source = 'manual';
	CREATE TABLE discovered_middlewares (
		server_id INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
		name      TEXT NOT NULL,
		type      TEXT NOT NULL,
		config    TEXT NOT NULL,
		PRIMARY KEY (server_id, name)
	);
	CREATE TABLE middlewares (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		name        TEXT NOT NULL UNIQUE,
		type        TEXT NOT NULL,
		config      TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		created_at  TIMESTAMP NOT NULL,
		updated_at  TIMESTAMP NOT NULL
	);
	CREATE TABLE certificates (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		domains    TEXT NOT NULL UNIQUE,
		cert_pem   TEXT NOT NULL,
		key_pem    TEXT NOT NULL,
		not_before TIMESTAMP NOT NULL,
		not_after  TIMESTAMP NOT NULL,
		created_at TIMESTAMP NOT NULL
	);`,
	`ALTER TABLE servers ADD COLUMN poll_interval INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE servers ADD COLUMN last_duration_ms INTEGER NOT NULL DEFAULT 0;`,
	`ALTER TABLE servers ADD COLUMN instance_id TEXT NOT NULL DEFAULT '';`,
	`CREATE TABLE api_tokens (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		name         TEXT NOT NULL,
		token_hash   TEXT NOT NULL UNIQUE,
		prefix       TEXT NOT NULL,
		role         TEXT NOT NULL,
		created_at   TIMESTAMP NOT NULL,
		expires_at   TIMESTAMP,
		last_used_at TIMESTAMP,
		last_used_ip TEXT NOT NULL DEFAULT ''
	);
	CREATE UNIQUE INDEX api_tokens_user_name_uq ON api_tokens(user_id, name COLLATE NOCASE);`,
	// TCP/UDP routes: HTTP, TCP and UDP routers of one app Traefik live in separate namespaces.
	`ALTER TABLE routes ADD COLUMN protocol TEXT NOT NULL DEFAULT 'http';
	ALTER TABLE routes ADD COLUMN lb_entrypoints TEXT NOT NULL DEFAULT '[]';
	DROP INDEX routes_discovered_uq;
	CREATE UNIQUE INDEX routes_discovered_uq ON routes(server_id, protocol, source_name) WHERE source = 'discovered';
	CREATE TABLE discovered_middlewares_v2 (
		server_id INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
		protocol  TEXT NOT NULL DEFAULT 'http',
		name      TEXT NOT NULL,
		type      TEXT NOT NULL,
		config    TEXT NOT NULL,
		PRIMARY KEY (server_id, protocol, name)
	);
	INSERT INTO discovered_middlewares_v2 (server_id, protocol, name, type, config)
		SELECT server_id, 'http', name, type, config FROM discovered_middlewares;
	DROP TABLE discovered_middlewares;
	ALTER TABLE discovered_middlewares_v2 RENAME TO discovered_middlewares;`,
	// Per-server action for routes that vanish from the app Traefik ('' = the global setting).
	`ALTER TABLE servers ADD COLUMN missing_action TEXT NOT NULL DEFAULT '';`,
}

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`); err != nil {
		return err
	}
	var v int
	err := s.db.QueryRowContext(ctx, `SELECT version FROM schema_version`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO schema_version (version) VALUES (0)`); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	for i := v; i < len(migrations); i++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE schema_version SET version = ?`, i+1); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// --- helpers -----------------------------------------------------------------

func now() time.Time { return time.Now().UTC().Truncate(time.Second) }

func toJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	return string(b)
}

func fromJSON[T any](s string) T {
	var v T
	_ = json.Unmarshal([]byte(s), &v)
	return v
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nullTime(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	tt := t.Time
	return &tt
}

// isUnique reports whether err is a SQLite unique-constraint violation.
func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

func wrapWriteErr(err error) error {
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return wrapWriteErr(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
