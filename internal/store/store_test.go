package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// A database from before HILP 2.0 keeps its Asks and who may interrupt.
func TestMigrateTo2(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range append(append([]string{}, migrations[:3]...),
		`CREATE TABLE schema_version (version INTEGER NOT NULL)`, `INSERT INTO schema_version VALUES (3)`,
		`INSERT INTO principals (id, password_hash, settings, created_at) VALUES ('a@x.y','','{"breakthrough":["critical"]}',''), ('b@x.y','','{"breakthrough":[]}',''), ('c@x.y','','{}','')`,
		`INSERT INTO agents (id, display_name, token_hash, created_at) VALUES ('o@x.y','O','h','')`,
		`INSERT INTO grants (principal, agent, created_at) VALUES ('a@x.y','o@x.y',''), ('b@x.y','o@x.y',''), ('c@x.y','o@x.y','')`,
		`INSERT INTO asks (id, agent, principal, body, body_hash, kind, mode, urgency, assurance, state, expires, created_at, updated_at) VALUES ('1','o@x.y','a@x.y','{}','','question','live','normal','A1','seen','','','')`,
		`INSERT INTO events (id, ask, principal, type, actor, state, body, body_hash, at) VALUES ('e','1','a@x.y','state','server','delivered','{}','','2026-12-08T00:00:00.000000Z')`) {
		if _, err := db.ExecContext(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	if db, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var proto, released string
	var revision int
	if err := db.QueryRow(`SELECT proto, revision, released_at FROM asks WHERE id = '1'`).Scan(&proto, &revision, &released); err != nil || proto != "2027-01" || revision != 1 || released == "" {
		t.Fatal(err, proto, revision, released)
	}
	for p, want := range map[string]bool{"a@x.y": true, "b@x.y": false, "c@x.y": true} {
		var may bool
		if err := db.QueryRow(`SELECT may_interrupt FROM grants WHERE principal = ?`, p).Scan(&may); err != nil || may != want {
			t.Fatal(p, may, err)
		}
	}
}
