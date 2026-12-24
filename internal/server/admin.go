package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jld2015/wavio/internal/crypto"
	"github.com/jld2015/wavio/internal/ids"
	"github.com/jld2015/wavio/internal/model"
)

// Admin holds the operator's commands (hilpd admin ...). They work on the
// database directly, so they run beside a live server.
type Admin struct {
	DB  *sql.DB
	Now func() time.Time
}

func (a *Admin) now() time.Time {
	if a.Now != nil {
		return a.Now().UTC()
	}
	return time.Now().UTC()
}

func (a *Admin) AddPrincipal(ctx context.Context, addr, name, password string) error {
	addr = strings.ToLower(addr)
	if !model.ValidAddress(addr) {
		return fmt.Errorf("%q is not an address like name@example.com", addr)
	}
	if len(password) < 12 {
		return fmt.Errorf("use a password of at least 12 characters")
	}
	h, err := crypto.HashPassword(password)
	if err != nil {
		return err
	}
	st, _ := json.Marshal(DefaultSettings())
	_, err = a.DB.ExecContext(ctx, `INSERT INTO principals (id, display_name, password_hash, settings, created_at) VALUES (?,?,?,?,?)`, addr, name, h, string(st), ts(a.now()))
	return err
}

func (a *Admin) SetPassword(ctx context.Context, addr, password string) error {
	if len(password) < 12 {
		return fmt.Errorf("use a password of at least 12 characters")
	}
	h, err := crypto.HashPassword(password)
	if err != nil {
		return err
	}
	addr = strings.ToLower(addr)
	if err := one(a.DB.ExecContext(ctx, `UPDATE principals SET password_hash = ? WHERE id = ?`, h, addr)); err != nil {
		return err
	}
	// A new password ends every session (setup.go does the same on a reset).
	_, err = a.DB.ExecContext(ctx, `DELETE FROM tokens WHERE principal = ?`, addr)
	return err
}

// EnableTOTP sets a new authenticator secret and returns its otpauth URI.
func (a *Admin) EnableTOTP(ctx context.Context, addr, issuer string) (string, error) {
	secret := crypto.NewTOTPSecret()
	if err := one(a.DB.ExecContext(ctx, `UPDATE principals SET totp_secret = ? WHERE id = ?`, secret, strings.ToLower(addr))); err != nil {
		return "", err
	}
	return fmt.Sprintf("otpauth://totp/%s:%s?secret=%s&issuer=%s&algorithm=SHA1&digits=6&period=30", issuer, addr, secret, issuer), nil
}

func (a *Admin) DisableTOTP(ctx context.Context, addr string) error {
	return one(a.DB.ExecContext(ctx, `UPDATE principals SET totp_secret = NULL WHERE id = ?`, strings.ToLower(addr)))
}

// AddAgent creates an agent allowed to ask the principal and returns its
// token, which is shown once and stored only as a hash. mayInterrupt says
// whether its critical Asks break the principal's quiet hours.
func (a *Admin) AddAgent(ctx context.Context, id, name, principal string, mayInterrupt bool) (string, error) {
	id = strings.ToLower(id)
	if !model.ValidAddress(id) {
		return "", fmt.Errorf("%q is not an agent address like otto.accounting@example.com", id)
	}
	if name == "" {
		name = id
	}
	tok := ids.Token("hag_")
	tx, err := a.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO agents (id, display_name, token_hash, created_at) VALUES (?,?,?,?)
		ON CONFLICT (id) DO UPDATE SET display_name = excluded.display_name`, id, name, ids.Hash(tok), ts(a.now())); err != nil {
		return "", err
	}
	var existing string
	tx.QueryRowContext(ctx, `SELECT token_hash FROM agents WHERE id = ?`, id).Scan(&existing)
	if existing != ids.Hash(tok) {
		tok = "" // the agent existed; keep its token
	}
	if principal != "" {
		if err := a.grant(ctx, tx, strings.ToLower(principal), id, mayInterrupt); err != nil {
			return "", err
		}
	}
	return tok, tx.Commit()
}

func (a *Admin) grant(ctx context.Context, tx *sql.Tx, principal, agent string, mayInterrupt bool) error {
	var n int
	tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM principals WHERE id = ?`, principal).Scan(&n)
	if n == 0 {
		return fmt.Errorf("no principal %s", principal)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO grants (principal, agent, may_interrupt, created_at) VALUES (?,?,?,?)
		ON CONFLICT DO UPDATE SET allowed = 1, may_interrupt = excluded.may_interrupt`, principal, agent, mayInterrupt, ts(a.now())); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO events (id, principal, type, actor, body, body_hash, at) VALUES (?,?,?,?,?,?,?)`,
		ids.NewULID(), principal, "agents", "admin", `{}`, "", ts(a.now()))
	return err
}

func (a *Admin) Grant(ctx context.Context, principal, agent string, mayInterrupt bool) error {
	tx, err := a.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := a.grant(ctx, tx, strings.ToLower(principal), strings.ToLower(agent), mayInterrupt); err != nil {
		return err
	}
	return tx.Commit()
}

// RotateAgentToken replaces an agent's token and returns the new one.
func (a *Admin) RotateAgentToken(ctx context.Context, id string) (string, error) {
	tok := ids.Token("hag_")
	return tok, one(a.DB.ExecContext(ctx, `UPDATE agents SET token_hash = ? WHERE id = ?`, ids.Hash(tok), strings.ToLower(id)))
}

// DisableAgent stops an agent and withdraws its open Asks (its "will").
func (a *Admin) DisableAgent(ctx context.Context, id string) (int, error) {
	id = strings.ToLower(id)
	if err := one(a.DB.ExecContext(ctx, `UPDATE agents SET enabled = 0 WHERE id = ?`, id)); err != nil {
		return 0, err
	}
	s := &Server{db: a.DB, cfg: Config{Now: a.now}, waiters: newNotifier()}
	n := 0
	err := s.withTx(ctx, func(t *txn) error {
		open, err := queryAsks(ctx, t, `agent = ? AND state IN ('submitted','held','delivered','seen','answered','input_required')`, id)
		if err != nil {
			return err
		}
		for _, ask := range open {
			// An earlier promote in this loop may have changed the row.
			if ask, err = loadAsk(ctx, t, ask.ID); err != nil {
				return err
			}
			if model.Terminal(ask.State) {
				continue
			}
			if _, err := t.event(ask, "", ask.name("withdraw"), "admin", Withdrawal{Reason: "the agent was disabled"}, model.Withdrawn); err != nil {
				return err
			}
			if err := t.quieten(ask); err != nil {
				return err
			}
			if ask.MergedInto == "" {
				if err := t.promote(ask); err != nil {
					return err
				}
			}
			n++
		}
		t.pushes = nil // the CLI does not push; apps see it at their next sync
		return nil
	})
	return n, err
}

func (a *Admin) EnableAgent(ctx context.Context, id string) error {
	return one(a.DB.ExecContext(ctx, `UPDATE agents SET enabled = 1 WHERE id = ?`, strings.ToLower(id)))
}

// VerifyDevice marks a pending device verified, for when no other device
// is at hand (the operator has checked the key id with the person).
func (a *Admin) VerifyDevice(ctx context.Context, id string) error {
	if err := a.deviceEvent(ctx, id, `UPDATE devices SET status = 'verified', verified_at = ?, verified_by = 'admin' WHERE id = ? AND status = 'pending'
		AND (key_id IS NOT NULL OR EXISTS (SELECT 1 FROM passkeys WHERE passkeys.device = devices.id AND passkeys.status = 'pending'))`, "verified"); err != nil {
		return err
	}
	_, err := a.DB.ExecContext(ctx, `UPDATE passkeys SET status = 'active', activated_at = ? WHERE device = ? AND status = 'pending'`, ts(a.now()), id)
	return err
}

func (a *Admin) RevokeDevice(ctx context.Context, id string) error {
	if err := a.deviceEvent(ctx, id, `UPDATE devices SET status = 'revoked', revoked_at = ? WHERE id = ? AND status != 'revoked'`, "revoked"); err != nil {
		return err
	}
	a.DB.ExecContext(ctx, `DELETE FROM tokens WHERE device = ?`, id)
	a.DB.ExecContext(ctx, `DELETE FROM pushers WHERE device = ?`, id)
	a.DB.ExecContext(ctx, `UPDATE passkeys SET status = 'revoked', revoked_at = ? WHERE device = ? AND status != 'revoked'`, ts(a.now()), id)
	return nil
}

func (a *Admin) deviceEvent(ctx context.Context, id, q, what string) error {
	var principal string
	if err := a.DB.QueryRowContext(ctx, `SELECT principal FROM devices WHERE id = ?`, id).Scan(&principal); err != nil {
		return fmt.Errorf("no device %s", id)
	}
	if err := one(a.DB.ExecContext(ctx, q, ts(a.now()), id)); err != nil {
		return fmt.Errorf("device %s is not in a state that allows this", id)
	}
	_, err := a.DB.ExecContext(ctx, `INSERT INTO events (id, principal, type, actor, body, body_hash, at) VALUES (?,?,?,?,?,?,?)`,
		ids.NewULID(), principal, "devices", "admin", fmt.Sprintf(`{"%s":"%s"}`, what, id), "", ts(a.now()))
	return err
}

// Rows returns a simple listing for the CLI.
func (a *Admin) Rows(ctx context.Context, q string, args ...any) ([][]string, error) {
	rows, err := a.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	out := [][]string{cols}
	for rows.Next() {
		vals := make([]sql.NullString, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		rows.Scan(ptrs...)
		row := make([]string, len(cols))
		for i, v := range vals {
			row[i] = v.String
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// Backup writes a consistent copy of the database to path.
func (a *Admin) Backup(ctx context.Context, path string) error {
	_, err := a.DB.ExecContext(ctx, `VACUUM INTO ?`, path)
	return err
}

func one(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("not found")
	}
	return nil
}
