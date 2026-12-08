// Package store opens the SQLite database that holds a HILP server's state
// and applies its schema. One file, so a backup is one copy.
package store

import (
	"context"
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite"
)

// Open opens (and creates) the database at path and migrates it.
func Open(path string) (*sql.DB, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_txlock=immediate", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One writer at a time keeps SQLite simple and correct; reads are fast.
	db.SetMaxOpenConns(1)
	if err := migrate(context.Background(), db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

var migrations = []string{
	// 1: initial schema.
	`
CREATE TABLE principals (
  id TEXT PRIMARY KEY,
  display_name TEXT NOT NULL DEFAULT '',
  password_hash TEXT NOT NULL,
  totp_secret TEXT,
  settings TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE TABLE agents (
  id TEXT PRIMARY KEY,
  display_name TEXT NOT NULL,
  token_hash TEXT NOT NULL UNIQUE,
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL
);
CREATE TABLE grants (
  principal TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
  agent TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
  allowed INTEGER NOT NULL DEFAULT 1,
  daily_limit INTEGER,
  created_at TEXT NOT NULL,
  PRIMARY KEY (principal, agent)
);
CREATE TABLE asks (
  id TEXT PRIMARY KEY,
  agent TEXT NOT NULL REFERENCES agents(id),
  principal TEXT NOT NULL REFERENCES principals(id),
  body TEXT NOT NULL,
  body_hash TEXT NOT NULL,
  kind TEXT NOT NULL,
  mode TEXT NOT NULL,
  topic TEXT NOT NULL DEFAULT '',
  urgency TEXT NOT NULL,
  assurance TEXT NOT NULL,
  dedupe TEXT,
  digest TEXT,
  state TEXT NOT NULL,
  merged_into TEXT,
  not_before TEXT,
  expires TEXT NOT NULL,
  reminders INTEGER NOT NULL DEFAULT 0,
  next_reminder TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  seq INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX asks_principal_state ON asks(principal, state);
CREATE INDEX asks_dedupe ON asks(principal, dedupe) WHERE dedupe IS NOT NULL;
CREATE INDEX asks_merged ON asks(merged_into) WHERE merged_into IS NOT NULL;
CREATE TABLE events (
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  id TEXT NOT NULL UNIQUE,
  ask TEXT REFERENCES asks(id),
  principal TEXT NOT NULL,
  agent TEXT,
  type TEXT NOT NULL,
  actor TEXT NOT NULL,
  state TEXT,
  body TEXT NOT NULL,
  body_hash TEXT NOT NULL,
  at TEXT NOT NULL
);
CREATE INDEX events_ask ON events(ask, seq);
CREATE INDEX events_agent ON events(agent, seq);
CREATE INDEX events_principal ON events(principal, seq);
CREATE TABLE devices (
  id TEXT PRIMARY KEY,
  principal TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  client_id TEXT NOT NULL,
  client_name TEXT NOT NULL,
  jwk TEXT,
  key_id TEXT UNIQUE,
  status TEXT NOT NULL,
  created_at TEXT NOT NULL,
  verified_at TEXT,
  verified_by TEXT,
  revoked_at TEXT,
  last_seen TEXT
);
CREATE TABLE tokens (
  hash TEXT PRIMARY KEY,
  kind TEXT NOT NULL,
  principal TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
  device TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  client_id TEXT NOT NULL,
  expires TEXT NOT NULL,
  used INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE auth_codes (
  hash TEXT PRIMARY KEY,
  principal TEXT NOT NULL,
  client_id TEXT NOT NULL,
  client_name TEXT NOT NULL,
  redirect_uri TEXT NOT NULL,
  challenge TEXT NOT NULL,
  device_name TEXT NOT NULL,
  expires TEXT NOT NULL,
  used INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE pushers (
  id TEXT PRIMARY KEY,
  principal TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
  device TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  kind TEXT NOT NULL,
  app_id TEXT NOT NULL,
  pushkey TEXT NOT NULL,
  url TEXT NOT NULL,
  data TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL,
  UNIQUE (device, app_id, pushkey)
);
CREATE TABLE policies (
  id TEXT PRIMARY KEY,
  principal TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
  agent TEXT NOT NULL,
  topic TEXT NOT NULL,
  text TEXT NOT NULL,
  response TEXT NOT NULL,
  created_at TEXT NOT NULL,
  revoked_at TEXT
);
CREATE TABLE server_keys (
  name TEXT PRIMARY KEY,
  value BLOB NOT NULL
);
`,
	// 2: passkeys (WebAuthn credentials) for the PWA's A2 approvals.
	`
CREATE TABLE passkeys (
  id TEXT PRIMARY KEY,
  principal TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
  device TEXT NOT NULL,
  name TEXT NOT NULL DEFAULT '',
  jwk TEXT NOT NULL,
  key_id TEXT NOT NULL,
  sign_count INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL,
  created_at TEXT NOT NULL,
  activated_at TEXT,
  revoked_at TEXT
);
CREATE INDEX passkeys_principal ON passkeys(principal);
`,
	// 3: one-time setup links, so an account's password can be set from a
	// phone (hilpd setup-link). Only the token's hash is kept.
	`
CREATE TABLE setup_links (
  hash TEXT PRIMARY KEY,
  address TEXT,
  created_by TEXT NOT NULL,
  created_at TEXT NOT NULL,
  expires TEXT NOT NULL,
  used_at TEXT
);
`,
}

func migrate(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`); err != nil {
		return err
	}
	var v int
	err := db.QueryRowContext(ctx, `SELECT version FROM schema_version`).Scan(&v)
	if err == sql.ErrNoRows {
		if _, err := db.ExecContext(ctx, `INSERT INTO schema_version VALUES (0)`); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	for i := v; i < len(migrations); i++ {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE schema_version SET version = ?`, i+1); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
