package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jld2015/wavio/internal/crypto"
	"github.com/jld2015/wavio/internal/ids"
	"github.com/jld2015/wavio/internal/model"
)

// SetupLinkTTL is how long a setup link works. Short, because whoever holds
// the link may choose the account's password.
const SetupLinkTTL = 30 * time.Minute

// SetupLink is a one-time link to set an account's password from a phone,
// so nobody needs a terminal to create the first account.
type SetupLink struct {
	URL     string
	Address string // empty: the server's first account, at any address
	Reset   bool   // the account exists; the link sets a new password
	Expires time.Time
}

var (
	errNoSetup      = errors.New("this setup link has expired or was already used")
	errHasPrincipal = errors.New("this server already has an account")
)

// countPrincipals reports how many accounts the server has.
func countPrincipals(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM principals`).Scan(&n)
	return n, err
}

// IssueSetupLink makes a one-time setup link. With no address it is for the
// server's first account and works only while no account exists. With an
// address it is the operator's explicit choice: it creates that account, or
// sets a new password for it if it exists. by records who asked ("admin" or
// "startup").
func (a *Admin) IssueSetupLink(ctx context.Context, publicURL, address, by string) (*SetupLink, error) {
	publicURL = strings.TrimRight(publicURL, "/")
	if u, err := url.Parse(publicURL); err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, errors.New("set HILP_PUBLIC_URL to the server's https URL, such as https://inbox.fernhill.example")
	}
	address = strings.ToLower(strings.TrimSpace(address))
	link := &SetupLink{Address: address, Expires: a.now().Add(SetupLinkTTL)}
	if address == "" {
		n, err := countPrincipals(ctx, a.DB)
		if err != nil {
			return nil, err
		}
		if n > 0 {
			return nil, errors.New("this server already has an account; name the address the link is for: hilpd setup-link <address>")
		}
	} else {
		if !model.ValidAddress(address) {
			return nil, fmt.Errorf("%q is not an address like name@example.com", address)
		}
		var n int
		a.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM principals WHERE id = ?`, address).Scan(&n)
		link.Reset = n > 0
	}
	tok := ids.Token("hsl_")
	var addr any
	if address != "" {
		addr = address
	}
	if _, err := a.DB.ExecContext(ctx, `INSERT INTO setup_links (hash, address, created_by, created_at, expires) VALUES (?,?,?,?,?)`,
		ids.Hash(tok), addr, by, ts(a.now()), ts(link.Expires)); err != nil {
		return nil, err
	}
	// Clear out links that can no longer be used.
	a.DB.ExecContext(ctx, `DELETE FROM setup_links WHERE expires < ? OR used_at IS NOT NULL`, ts(a.now().Add(-24*time.Hour)))
	link.URL = publicURL + "/setup/" + tok
	return link, nil
}

type setupRow struct {
	address string // empty: the first account
	reset   bool
}

// loadSetup checks a setup token: unused, in time, and (for a first-account
// link) only while the server still has no account.
func loadSetup(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, tok string, now time.Time) (*setupRow, error) {
	if !strings.HasPrefix(tok, "hsl_") {
		return nil, errNoSetup
	}
	var addr sql.NullString
	var exp string
	var used sql.NullString
	if err := q.QueryRowContext(ctx, `SELECT address, expires, used_at FROM setup_links WHERE hash = ?`, ids.Hash(tok)).Scan(&addr, &exp, &used); err != nil {
		return nil, errNoSetup
	}
	if used.Valid || !parseTS(exp).After(now) {
		return nil, errNoSetup
	}
	row := &setupRow{address: addr.String}
	if !addr.Valid {
		n, err := countPrincipals(ctx, q)
		if err != nil {
			return nil, err
		}
		if n > 0 {
			return nil, errHasPrincipal
		}
		return row, nil
	}
	var n int
	q.QueryRowContext(ctx, `SELECT COUNT(*) FROM principals WHERE id = ?`, addr.String).Scan(&n)
	row.reset = n > 0
	return row, nil
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	tok := r.PathValue("token")
	row, err := loadSetup(r.Context(), s.db, tok, s.now())
	if err != nil {
		s.renderSetupError(w, err)
		return
	}
	s.renderSetup(w, tok, row, setupForm{Address: row.address}, "")
}

type setupForm struct {
	Address, Name string
}

func (s *Server) handleSetupPost(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		s.renderError(w, "bad form")
		return
	}
	tok := r.PathValue("token")
	f := setupForm{Address: strings.ToLower(strings.TrimSpace(r.PostForm.Get("address"))), Name: strings.TrimSpace(r.PostForm.Get("name"))}
	if len([]rune(f.Name)) > 64 {
		f.Name = string([]rune(f.Name)[:64])
	}
	pw, again := r.PostForm.Get("password"), r.PostForm.Get("password2")
	var row *setupRow
	var formErr string
	err := s.withTx(r.Context(), func(t *txn) error {
		var err error
		row, err = loadSetup(t.ctx, t, tok, t.now)
		if err != nil {
			return err
		}
		if row.address != "" {
			f.Address = row.address // a link for one address can't set up another
		}
		switch {
		case !model.ValidAddress(f.Address):
			formErr = "Enter your address, like name@example.com."
		case len([]rune(pw)) < 12:
			formErr = "Use a password of at least 12 characters."
		case pw != again:
			formErr = "The two passwords differ."
		}
		if formErr != "" {
			return nil
		}
		h, err := crypto.HashPassword(pw)
		if err != nil {
			return err
		}
		if row.reset {
			if _, err := t.ExecContext(t.ctx, `UPDATE principals SET password_hash = ? WHERE id = ?`, h, f.Address); err != nil {
				return err
			}
			// A reset is how a leaked password is recovered: end every
			// session, so a token taken with the old password stops working
			// (OWASP ASVS 5.0 V7.4.3). Devices and passkeys stay.
			if _, err := t.ExecContext(t.ctx, `DELETE FROM tokens WHERE principal = ?`, f.Address); err != nil {
				return err
			}
		} else {
			st, _ := json.Marshal(DefaultSettings())
			if _, err := t.ExecContext(t.ctx, `INSERT INTO principals (id, display_name, password_hash, settings, created_at) VALUES (?,?,?,?,?)`,
				f.Address, f.Name, h, string(st), ts(t.now)); err != nil {
				return err
			}
		}
		_, err = t.ExecContext(t.ctx, `UPDATE setup_links SET used_at = ? WHERE hash = ? AND used_at IS NULL`, ts(t.now), ids.Hash(tok))
		return err
	})
	if err != nil {
		if errors.Is(err, errNoSetup) || errors.Is(err, errHasPrincipal) {
			s.renderSetupError(w, err)
			return
		}
		s.internal(w, err)
		return
	}
	if formErr != "" {
		s.renderSetup(w, tok, row, f, formErr)
		return
	}
	s.log.Info("setup link used", "principal", f.Address, "reset", row.reset)
	s.renderSetupDone(w, f.Address, row.reset)
}

var setupTmpl = template.Must(template.New("setup").Parse(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<meta name="robots" content="noindex">
<meta name="theme-color" content="#f2f2f7" media="(prefers-color-scheme: light)"><meta name="theme-color" content="#000000" media="(prefers-color-scheme: dark)">
<title>Set up Wavio</title>
<style>` + pageCSS + `
.steps{margin:22px 0 0;padding:0;list-style:none;counter-reset:s}
.steps li{counter-increment:s;display:flex;gap:12px;align-items:flex-start;font-size:15px;color:var(--ink2);margin:0 0 14px}
.steps li::before{content:counter(s);flex:none;width:26px;height:26px;border-radius:13px;background:var(--fill);color:var(--ink);font-weight:650;font-size:14px;display:flex;align-items:center;justify-content:center}
.steps strong{color:var(--ink)}
a.go{display:flex;align-items:center;justify-content:center;text-decoration:none;font-weight:650;min-height:54px;border-radius:18px;background:var(--accent);color:#fff;margin-top:26px}
.fixed{background:transparent;box-shadow:none;padding-left:4px;padding-right:4px;color:var(--ink2)}
</style></head><body><main>
<svg viewBox="0 0 48 48" aria-hidden="true"><path d="M6 24A9 9 0 0 1 24 24A9 9 0 0 0 42 24" fill="none" stroke="currentColor" stroke-width="6.4" stroke-linecap="round"/><circle cx="33" cy="24" r="3.6" fill="#0a84ff"/></svg>
{{if .Error}}<p class="err">{{.Error}}</p>{{end}}
{{if .Done}}
<h1>{{if .Reset}}Password changed{{else}}You’re set up{{end}}</h1>
<p>{{if .Reset}}The new password for <strong>{{.Address}}</strong> is saved.{{else}}Your inbox on <strong>{{.Host}}</strong> is ready for <strong>{{.Address}}</strong>.{{end}}</p>
<ol class="steps">
<li><span>On iPhone or iPad, open Wavio below, tap <strong>Share</strong>, then <strong>Add to Home Screen</strong>, and open it from there. Notifications need it.</span></li>
<li><span>Tap <strong>Use password</strong> and enter the one you just chose. You need it only this once.</span></li>
<li><span>Create a <strong>passkey</strong> when Wavio offers it. Face ID then signs you in and signs your approvals.</span></li>
</ol>
<a class="go" href="{{.AppURL}}">Open Wavio</a>
{{else if .Token}}
<h1>{{if .Reset}}Choose a new password{{else}}Set up Wavio{{end}}</h1>
<p>{{if .Reset}}For <strong>{{.Address}}</strong> on <strong>{{.Host}}</strong>.{{else}}Create your account on <strong>{{.Host}}</strong>. This link works once, for 30 minutes.{{end}}</p>
<form method="post" action="/setup/{{.Token}}" autocomplete="on">
{{if .Fixed}}<label for="a">Address</label><input id="a" class="fixed" name="address" type="email" autocomplete="username" value="{{.Address}}" readonly>
{{else}}<label for="a">Your address</label><input id="a" name="address" type="email" autocomplete="username" inputmode="email" placeholder="you@example.com" value="{{.Address}}" required>{{end}}
{{if not .Reset}}<label for="n">Your name</label><input id="n" name="name" autocomplete="name" value="{{.Name}}" maxlength="64">{{end}}
<label for="p">Password</label><input id="p" name="password" type="password" autocomplete="new-password" minlength="12" required>
<label for="p2">Password again</label><input id="p2" name="password2" type="password" autocomplete="new-password" minlength="12" required>
<p style="margin:8px 4px 0;font-size:13px">At least 12 characters. Your phone can suggest a strong one and remember it.</p>
<div class="row"><button class="go" type="submit">{{if .Reset}}Save password{{else}}Create account{{end}}</button></div>
</form>
{{end}}
</main></body></html>`))

func (s *Server) host() string {
	if u, err := url.Parse(s.cfg.PublicURL); err == nil && u.Host != "" {
		return u.Host
	}
	return s.cfg.PublicURL
}

func setupHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("X-Robots-Tag", "noindex")
}

func (s *Server) renderSetup(w http.ResponseWriter, tok string, row *setupRow, f setupForm, errMsg string) {
	setupHeaders(w)
	if errMsg != "" {
		w.WriteHeader(400)
	}
	setupTmpl.Execute(w, map[string]any{"Token": tok, "Address": f.Address, "Name": f.Name, "Fixed": row.address != "",
		"Reset": row.reset, "Host": s.host(), "Error": errMsg})
}

func (s *Server) renderSetupDone(w http.ResponseWriter, addr string, reset bool) {
	setupHeaders(w)
	setupTmpl.Execute(w, map[string]any{"Done": true, "Address": addr, "Reset": reset, "Host": s.host(),
		"AppURL": "/app/?" + url.Values{"address": {addr}}.Encode()})
}

func (s *Server) renderSetupError(w http.ResponseWriter, err error) {
	msg := "This setup link has expired or was already used. Ask the server’s operator for a new one."
	switch {
	case errors.Is(err, errNoSetup):
	case errors.Is(err, errHasPrincipal):
		msg = "This server already has an account, so this link no longer works. Ask the server’s operator for a link for your address."
	default:
		s.log.Error("setup link", "err", err)
		msg = "Something went wrong on the server. Try the link again in a moment."
	}
	setupHeaders(w)
	w.WriteHeader(410)
	setupTmpl.Execute(w, map[string]any{"Error": msg})
}
