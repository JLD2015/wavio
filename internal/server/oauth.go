package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jld2015/wavio/internal/crypto"
	"github.com/jld2015/wavio/internal/ids"
	"github.com/jld2015/wavio/internal/model"
)

const (
	accessTTL  = time.Hour
	refreshTTL = 90 * 24 * time.Hour
	codeTTL    = 2 * time.Minute
	formTTL    = 15 * time.Minute
)

func (s *Server) handleDiscovery(w http.ResponseWriter, r *http.Request) {
	base := s.cfg.PublicURL
	writeJSON(w, 200, map[string]any{
		"hilp": map[string]any{
			"versions":             []string{model.Version},
			"server":               base,
			"agent_api":            base + "/agent/v1",
			"client_api":           base + "/client/v1",
			"authorization_server": base,
			"features":             []string{"sync", "long-poll", "passkeys", "device-keys", "web-push", "standing-rules", "dedupe", "follow-ups", "unifiedpush"},
			"web_push":             map[string]any{"vapid_public_key": s.vapid.PublicKey()},
			"webauthn":             map[string]any{"rp_id": s.rp().ID, "origin": s.rp().Origin},
			"pwa":                  map[string]any{"url": base + "/app/", "client_id": s.pwaClientID()},
			"extensions":           []string{},
			"answer_types":         model.AnswerTypes,
			"kinds":                model.Kinds,
			"assurance":            []string{"A1", "A2"},
			"signature_algs":       []string{"ES256"},
		},
	})
}

// handleASMetadata is RFC 8414 authorization server metadata.
func (s *Server) handleASMetadata(w http.ResponseWriter, r *http.Request) {
	base := s.cfg.PublicURL
	writeJSON(w, 200, map[string]any{
		"issuer":                                         base,
		"authorization_endpoint":                         base + "/oauth/authorize",
		"token_endpoint":                                 base + "/oauth/token",
		"revocation_endpoint":                            base + "/oauth/revoke",
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token", grantPasskey},
		"hilp_passkey_options_endpoint":                  base + "/oauth/passkey/options",
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"scopes_supported":                               []string{"hilp"},
		"client_id_metadata_document_supported":          true,
		"authorization_response_iss_parameter_supported": true,
	})
}

// ---- Client ID Metadata Documents ----

// ClientMetadata is an app's public description, fetched from its client_id URL.
type ClientMetadata struct {
	ClientID     string   `json:"client_id"`
	ClientName   string   `json:"client_name"`
	ClientURI    string   `json:"client_uri,omitempty"`
	LogoURI      string   `json:"logo_uri,omitempty"`
	RedirectURIs []string `json:"redirect_uris"`
}

type metaEntry struct {
	md  *ClientMetadata
	at  time.Time
	err error
}

// maxMetaEntries bounds the cache: anyone can make the server look up a
// client_id, so neither the number nor the length of the ids it keeps may grow
// without limit.
const (
	maxMetaEntries  = 256
	maxClientIDSize = 512
)

type metadataCache struct {
	mu      sync.Mutex
	entries map[string]metaEntry
}

func (s *Server) validClientIDURL(id string) bool {
	if len(id) > maxClientIDSize {
		return false
	}
	u, err := url.Parse(id)
	if err != nil || u.Fragment != "" || u.User != nil || u.Host == "" || u.Path == "" || u.Path == "/" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	return s.cfg.Dev && u.Scheme == "http"
}

func (s *Server) clientMetadata(ctx context.Context, id string) (*ClientMetadata, error) {
	if id == s.pwaClientID() {
		return s.pwaMetadata(), nil
	}
	if !s.validClientIDURL(id) {
		return nil, errors.New("client_id must be an https URL of the app's metadata document")
	}
	s.meta.mu.Lock()
	e, ok := s.meta.entries[id]
	s.meta.mu.Unlock()
	if ok && time.Since(e.at) < 10*time.Minute {
		return e.md, e.err
	}
	md, err := s.fetchMetadata(ctx, id)
	s.meta.mu.Lock()
	if len(s.meta.entries) >= maxMetaEntries {
		// Make room: drop failures and stale entries first, then anything.
		for k, e := range s.meta.entries {
			if e.err != nil || time.Since(e.at) >= 10*time.Minute {
				delete(s.meta.entries, k)
			}
		}
		for k := range s.meta.entries {
			if len(s.meta.entries) < maxMetaEntries {
				break
			}
			delete(s.meta.entries, k)
		}
	}
	s.meta.entries[id] = metaEntry{md: md, at: time.Now(), err: err}
	s.meta.mu.Unlock()
	return md, err
}

func (s *Server) fetchMetadata(ctx context.Context, id string) (*ClientMetadata, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", id, nil)
	req.Header.Set("Accept", "application/json")
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not fetch the app's metadata: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("the app's metadata returned %d", resp.StatusCode)
	}
	var md ClientMetadata
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&md); err != nil {
		return nil, fmt.Errorf("the app's metadata is not JSON: %v", err)
	}
	if md.ClientID != id {
		return nil, errors.New("the app's metadata names a different client_id")
	}
	if strings.TrimSpace(md.ClientName) == "" || len(md.RedirectURIs) == 0 {
		return nil, errors.New("the app's metadata needs client_name and redirect_uris")
	}
	return &md, nil
}

// safeHTTPClient refuses redirects and, outside dev, private addresses, so
// fetching client metadata or posting to push URLs can't reach the LAN.
func safeHTTPClient(dev bool) *http.Client {
	d := &net.Dialer{Timeout: 5 * time.Second}
	if !dev {
		d.Control = func(network, address string, _ syscall.RawConn) error {
			host, _, _ := net.SplitHostPort(address)
			ip := net.ParseIP(host)
			if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
				return fmt.Errorf("refusing to connect to %s", host)
			}
			return nil
		}
	}
	tr := &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 10 * time.Second, Proxy: http.ProxyFromEnvironment}
	return &http.Client{Transport: tr, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// ---- Authorization endpoint ----

type authzParams struct {
	ClientID, RedirectURI, State, Challenge, Scope string
}

func (s *Server) parseAuthz(ctx context.Context, get func(string) string) (*authzParams, *ClientMetadata, string) {
	p := &authzParams{ClientID: get("client_id"), RedirectURI: get("redirect_uri"), State: get("state"), Challenge: get("code_challenge"), Scope: get("scope")}
	md, err := s.clientMetadata(ctx, p.ClientID)
	if err != nil {
		return nil, nil, err.Error()
	}
	found := false
	for _, u := range md.RedirectURIs {
		if u == p.RedirectURI {
			found = true
		}
	}
	if !found {
		return nil, nil, "redirect_uri is not one of the app's redirect_uris"
	}
	if ru, err := url.Parse(p.RedirectURI); err != nil || ru.Fragment != "" || ru.Scheme == "" || (ru.Scheme == "http" && !s.cfg.Dev && !isLoopback(ru.Hostname())) {
		return nil, nil, "redirect_uri must be https, loopback or an app's own scheme"
	}
	return p, md, ""
}

func isLoopback(h string) bool {
	ip := net.ParseIP(h)
	return h == "localhost" || (ip != nil && ip.IsLoopback())
}

func redirectWith(w http.ResponseWriter, r *http.Request, redirectURI string, q url.Values) {
	u, _ := url.Parse(redirectURI)
	vals := u.Query()
	for k, v := range q {
		vals[k] = v
	}
	u.RawQuery = vals.Encode()
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

func (s *Server) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p, md, msg := s.parseAuthz(r.Context(), q.Get)
	if msg != "" {
		// Never redirect to an unverified redirect_uri.
		s.renderError(w, msg)
		return
	}
	errRedirect := func(code, desc string) {
		redirectWith(w, r, p.RedirectURI, url.Values{"error": {code}, "error_description": {desc}, "state": {p.State}, "iss": {s.cfg.PublicURL}})
	}
	if q.Get("response_type") != "code" {
		errRedirect("unsupported_response_type", "response_type must be code")
		return
	}
	if q.Get("code_challenge_method") != "S256" || len(p.Challenge) != 43 {
		errRedirect("invalid_request", "PKCE with S256 is required")
		return
	}
	if p.Scope != "" && p.Scope != "hilp" {
		errRedirect("invalid_scope", "the scope is hilp")
		return
	}
	s.renderLogin(w, r, p, md, q.Get("login_hint"), "")
}

func (s *Server) formToken(p *authzParams, issued int64) string {
	return crypto.MAC(s.formKey, strings.Join([]string{p.ClientID, p.RedirectURI, p.State, p.Challenge, strconv.FormatInt(issued, 10)}, "\x00"))
}

func (s *Server) handleAuthorizePost(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		s.renderError(w, "bad form")
		return
	}
	p, md, msg := s.parseAuthz(r.Context(), r.PostForm.Get)
	if msg != "" {
		s.renderError(w, msg)
		return
	}
	issued, _ := strconv.ParseInt(r.PostForm.Get("issued"), 10, 64)
	if r.PostForm.Get("form_token") != s.formToken(p, issued) || time.Since(time.Unix(issued, 0)) > formTTL {
		s.renderError(w, "This sign-in page has expired. Start again from the app.")
		return
	}
	if r.PostForm.Get("action") == "deny" {
		redirectWith(w, r, p.RedirectURI, url.Values{"error": {"access_denied"}, "state": {p.State}, "iss": {s.cfg.PublicURL}})
		return
	}
	addr := strings.ToLower(strings.TrimSpace(r.PostForm.Get("address")))
	pw := r.PostForm.Get("password")
	code := r.PostForm.Get("totp")
	device := strings.TrimSpace(r.PostForm.Get("device_name"))
	if device == "" {
		device = deviceGuess(r.UserAgent(), md.ClientName)
	}
	if len([]rune(device)) > 64 {
		device = string([]rune(device)[:64])
	}
	if wait := s.throttle.blocked(addr); wait > 0 {
		s.renderLogin(w, r, p, md, addr, fmt.Sprintf("Too many attempts. Try again in %d minutes.", int(wait.Minutes())+1))
		return
	}
	// Each check is 600,000 PBKDF2 rounds and anyone can post this form (the
	// throttle is per address, and made-up addresses cost the same): only a
	// few checks run at once, the rest wait their turn or are told to.
	select {
	case s.pwSlots <- struct{}{}:
	case <-time.After(10 * time.Second):
		s.renderLogin(w, r, p, md, addr, "The server is busy. Try again in a minute.")
		return
	case <-r.Context().Done():
		return
	}
	var hash string
	var totp sql.NullString
	err := s.db.QueryRowContext(r.Context(), `SELECT password_hash, totp_secret FROM principals WHERE id = ?`, addr).Scan(&hash, &totp)
	ok := err == nil && checkPassword(hash, pw)
	if err != nil {
		checkPassword("pbkdf2-sha256$600000$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", pw) // same time either way
	}
	<-s.pwSlots
	if ok && totp.Valid && !crypto.CheckTOTP(totp.String, code, time.Now()) {
		ok = false
	}
	if !ok {
		s.throttle.fail(addr)
		s.renderLogin(w, r, p, md, addr, "The address, password or code is not right.")
		return
	}
	s.throttle.reset(addr)
	c := ids.Token("hac_")
	if _, err := s.db.ExecContext(r.Context(), `INSERT INTO auth_codes (hash, principal, client_id, client_name, redirect_uri, challenge, device_name, expires) VALUES (?,?,?,?,?,?,?,?)`,
		ids.Hash(c), addr, p.ClientID, md.ClientName, p.RedirectURI, p.Challenge, device, ts(s.now().Add(codeTTL))); err != nil {
		s.internal(w, err)
		return
	}
	redirectWith(w, r, p.RedirectURI, url.Values{"code": {c}, "state": {p.State}, "iss": {s.cfg.PublicURL}})
}

// ---- Token endpoint ----

func tokenError(w http.ResponseWriter, status int, code, desc string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": desc})
}

func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		tokenError(w, 400, "invalid_request", "send application/x-www-form-urlencoded")
		return
	}
	f := r.PostForm
	switch f.Get("grant_type") {
	case "authorization_code":
		s.tokenFromCode(w, r, f)
	case "refresh_token":
		s.tokenFromRefresh(w, r, f)
	case grantPasskey:
		s.tokenFromPasskey(w, r, f)
	default:
		tokenError(w, 400, "unsupported_grant_type", "authorization_code, refresh_token or "+grantPasskey)
	}
}

func (s *Server) tokenFromCode(w http.ResponseWriter, r *http.Request, f url.Values) {
	var out map[string]any
	err := s.withTx(r.Context(), func(t *txn) error {
		var principal, clientID, clientName, redirect, challenge, device, exp string
		var used int
		err := t.QueryRowContext(t.ctx, `SELECT principal, client_id, client_name, redirect_uri, challenge, device_name, expires, used FROM auth_codes WHERE hash = ?`,
			ids.Hash(f.Get("code"))).Scan(&principal, &clientID, &clientName, &redirect, &challenge, &device, &exp, &used)
		if err != nil || used == 1 || parseTS(exp).Before(t.now) || clientID != f.Get("client_id") || redirect != f.Get("redirect_uri") || !crypto.CheckPKCE(f.Get("code_verifier"), challenge) {
			return errInvalidGrant
		}
		if _, err := t.ExecContext(t.ctx, `UPDATE auth_codes SET used = 1 WHERE hash = ?`, ids.Hash(f.Get("code"))); err != nil {
			return err
		}
		dev, err := t.addDevice(principal, device, clientID, clientName)
		if err != nil {
			return err
		}
		out, err = t.issueTokens(principal, dev, clientID)
		return err
	})
	if errors.Is(err, errInvalidGrant) {
		tokenError(w, 400, "invalid_grant", "the code is invalid, used or expired, or PKCE failed")
		return
	}
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, 200, out)
}

var errInvalidGrant = errors.New("invalid_grant")

func (t *txn) addDevice(principal, name, clientID, clientName string) (string, error) {
	dev := ids.Short("dev_")
	if _, err := t.ExecContext(t.ctx, `INSERT INTO devices (id, principal, name, client_id, client_name, status, created_at, last_seen) VALUES (?,?,?,?,?,?,?,?)`,
		dev, principal, name, clientID, clientName, "new", ts(t.now), ts(t.now)); err != nil {
		return "", err
	}
	return dev, t.principalEvent(principal, "devices", "server", map[string]any{"added": dev})
}

func (t *txn) issueTokens(principal, device, clientID string) (map[string]any, error) {
	at, rt := ids.Token("hat_"), ids.Token("hrt_")
	for _, tk := range []struct {
		tok, kind string
		ttl       time.Duration
	}{{at, "access", accessTTL}, {rt, "refresh", refreshTTL}} {
		if _, err := t.ExecContext(t.ctx, `INSERT INTO tokens (hash, kind, principal, device, client_id, expires) VALUES (?,?,?,?,?,?)`,
			ids.Hash(tk.tok), tk.kind, principal, device, clientID, ts(t.now.Add(tk.ttl))); err != nil {
			return nil, err
		}
	}
	// Expired tokens are cleaned up as new ones are issued.
	t.ExecContext(t.ctx, `DELETE FROM tokens WHERE expires < ?`, ts(t.now))
	return map[string]any{"access_token": at, "token_type": "Bearer", "expires_in": int(accessTTL.Seconds()), "refresh_token": rt, "scope": "hilp", "device_id": device, "principal": principal}, nil
}

func (s *Server) tokenFromRefresh(w http.ResponseWriter, r *http.Request, f url.Values) {
	var out map[string]any
	reused := false
	err := s.withTx(r.Context(), func(t *txn) error {
		h := ids.Hash(f.Get("refresh_token"))
		var principal, device, clientID, exp, status string
		var used int
		err := t.QueryRowContext(t.ctx, `SELECT t.principal, t.device, t.client_id, t.expires, t.used, d.status FROM tokens t JOIN devices d ON d.id = t.device WHERE t.hash = ? AND t.kind = 'refresh'`, h).
			Scan(&principal, &device, &clientID, &exp, &used, &status)
		if err != nil || parseTS(exp).Before(t.now) || clientID != f.Get("client_id") || status == "revoked" {
			return errInvalidGrant
		}
		if used == 1 {
			// A refresh token used twice was stolen or replayed: sign the device out.
			reused = true
			_, err := t.ExecContext(t.ctx, `DELETE FROM tokens WHERE device = ?`, device)
			return err
		}
		if _, err := t.ExecContext(t.ctx, `UPDATE tokens SET used = 1, expires = ? WHERE hash = ?`, ts(t.now.Add(time.Minute)), h); err != nil {
			return err
		}
		out, err = t.issueTokens(principal, device, clientID)
		return err
	})
	if reused || errors.Is(err, errInvalidGrant) {
		tokenError(w, 400, "invalid_grant", "the refresh token is invalid, expired or was already used")
		return
	}
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, 200, out)
}

// handleRevoke is RFC 7009: revoking either token ends that device's session.
func (s *Server) handleRevoke(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	r.ParseForm()
	var device string
	if err := s.db.QueryRowContext(r.Context(), `SELECT device FROM tokens WHERE hash = ?`, ids.Hash(r.PostForm.Get("token"))).Scan(&device); err == nil {
		s.db.ExecContext(r.Context(), `DELETE FROM tokens WHERE device = ?`, device)
	}
	w.WriteHeader(200)
}

// checkPassword is crypto.CheckPassword; tests replace it to watch it.
var checkPassword = crypto.CheckPassword

// passwordChecks is how many sign-in password checks run at once.
const passwordChecks = 2

// ---- Login throttle ----

type throttle struct {
	mu    sync.Mutex
	fails map[string][]time.Time
}

func newThrottle() *throttle { return &throttle{fails: map[string][]time.Time{}} }

func (t *throttle) blocked(addr string) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	f := t.recent(addr)
	if len(f) >= 5 {
		return 15*time.Minute - time.Since(f[len(f)-5])
	}
	return 0
}

func (t *throttle) recent(addr string) []time.Time {
	var keep []time.Time
	for _, x := range t.fails[addr] {
		if time.Since(x) < 15*time.Minute {
			keep = append(keep, x)
		}
	}
	t.fails[addr] = keep
	return keep
}

func (t *throttle) fail(addr string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.fails[addr] = append(t.recent(addr), time.Now())
}

func (t *throttle) reset(addr string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.fails, addr)
}

// ---- Pages ----

var pageTmpl = template.Must(template.New("page").Parse(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<meta name="theme-color" content="#f2f2f7" media="(prefers-color-scheme: light)"><meta name="theme-color" content="#000000" media="(prefers-color-scheme: dark)">
<title>Sign in to Wavio</title>
<style>
` + pageCSS + `</style></head><body><main>
<svg viewBox="0 0 48 48" aria-hidden="true"><path d="M6 24A9 9 0 0 1 24 24A9 9 0 0 0 42 24" fill="none" stroke="currentColor" stroke-width="6.4" stroke-linecap="round"/><circle cx="33" cy="24" r="3.6" fill="#0a84ff"/></svg>
{{if .Error}}<p class="err">{{.Error}}</p>{{end}}
{{if .App}}
{{if .Own}}<h1>Sign in to Wavio</h1>
<p>Your inbox on <strong>{{.Host}}</strong>.</p>{{else}}<h1>Sign in to your inbox</h1>
<p><strong>{{.App}}</strong> wants to read and answer what your agents ask you, on this server.<br><code>{{.ClientID}}</code></p>{{end}}
<form method="post" action="/oauth/authorize" autocomplete="on">
{{range $k, $v := .Hidden}}<input type="hidden" name="{{$k}}" value="{{$v}}">{{end}}
<label for="a">Address</label><input id="a" name="address" type="email" autocomplete="username" value="{{.Address}}" required>
<label for="p">Password</label><input id="p" name="password" type="password" autocomplete="current-password" required>
<details{{if .Error}} open{{end}}><summary>I use an authenticator app</summary><label for="t">Authenticator code</label><input id="t" name="totp" inputmode="numeric" autocomplete="one-time-code"></details>
<div class="row"><button class="no" name="action" value="deny" formnovalidate>Cancel</button><button class="go" name="action" value="allow">Sign in</button></div>
</form>
{{end}}
</main></body></html>`))

// pageCSS styles the server's own pages (sign-in and setup), like the app.
const pageCSS = `:root{--bg:#f2f2f7;--surface:#fff;--ink:#000;--ink2:#6c6c70;--ink3:#a1a1a6;--fill:rgba(118,118,128,.18);--accent:#007aff;--bad:#ff3b30;--badbg:rgba(255,59,48,.1);--shadow:0 1px 2px rgba(0,0,0,.04);color-scheme:light dark}
@media (prefers-color-scheme:dark){:root{--bg:#000;--surface:#1c1c1e;--ink:#fff;--ink2:#98989f;--ink3:#636366;--fill:rgba(118,118,128,.32);--accent:#0a84ff;--bad:#ff453a;--badbg:rgba(255,69,58,.16);--shadow:none}}
*{box-sizing:border-box}
body{font:17px/1.4 system-ui,-apple-system,Segoe UI,Roboto,sans-serif;background:var(--bg);color:var(--ink);margin:0;display:flex;justify-content:center;-webkit-font-smoothing:antialiased;-webkit-tap-highlight-color:transparent}
main{max-width:420px;width:100%;padding:calc(env(safe-area-inset-top) + 36px) 24px calc(env(safe-area-inset-bottom) + 24px)}
svg{display:block;width:44px;height:44px;margin-bottom:18px}
h1{font-size:30px;line-height:1.1;font-weight:800;letter-spacing:-.03em;margin:0 0 8px}
p{font-size:15px;color:var(--ink2);margin:0 0 6px}p strong{color:var(--ink)}
label{display:block;font-size:13px;font-weight:600;margin:16px 4px 6px;color:var(--ink2)}
input{width:100%;font:inherit;color:var(--ink);padding:14px 16px;border:0;border-radius:16px;background:var(--surface);box-shadow:var(--shadow);outline:0;-webkit-appearance:none;appearance:none}
input:focus{box-shadow:0 0 0 2px var(--accent)}
.row{display:flex;gap:10px;margin-top:26px}
button{flex:1;font:inherit;font-weight:650;min-height:54px;border-radius:18px;border:0;cursor:pointer;color:var(--ink);background:var(--fill);transition:transform .18s,opacity .18s}
button:active{transform:scale(.97);opacity:.8}
.go{flex:2;background:var(--accent);color:#fff}
.err{background:var(--badbg);color:var(--bad);padding:12px 14px;border-radius:16px;font-size:15px;font-weight:550;margin-bottom:18px}
summary{font-size:15px;color:var(--accent);margin:16px 4px 0;cursor:pointer;list-style:none}summary::-webkit-details-marker{display:none}details[open] summary{display:none}
code{font:12px ui-monospace,SFMono-Regular,Menlo,monospace;color:var(--ink3);word-break:break-all}
`

// deviceGuess names the device from its User-Agent, so nobody is asked for a name.
func deviceGuess(ua, fallback string) string {
	for _, d := range []struct{ key, name string }{{"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Android", "Android phone"}, {"Macintosh", "Mac"}, {"Windows", "Windows PC"}, {"CrOS", "Chromebook"}, {"Linux", "Linux computer"}} {
		if strings.Contains(ua, d.key) {
			return d.name
		}
	}
	return fallback
}

func (s *Server) renderLogin(w http.ResponseWriter, r *http.Request, p *authzParams, md *ClientMetadata, addr, errMsg string) {
	issued := time.Now().Unix()
	hidden := map[string]string{
		"client_id": p.ClientID, "redirect_uri": p.RedirectURI, "state": p.State, "code_challenge": p.Challenge,
		"scope": p.Scope, "issued": strconv.FormatInt(issued, 10), "form_token": s.formToken(p, issued),
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self' "+formActionTarget(p.RedirectURI)+"; frame-ancestors 'none'")
	w.Header().Set("X-Frame-Options", "DENY")
	host := s.cfg.PublicURL
	if u, err := url.Parse(host); err == nil {
		host = u.Host
	}
	pageTmpl.Execute(w, map[string]any{"App": md.ClientName, "ClientID": p.ClientID, "Hidden": hidden, "Address": addr, "Error": errMsg,
		"Own": p.ClientID == s.pwaClientID(), "Host": host})
}

// formActionTarget lets the form's redirect reach the app (CSP form-action
// also applies to redirects after a form post in some browsers).
func formActionTarget(redirect string) string {
	u, err := url.Parse(redirect)
	if err != nil {
		return ""
	}
	if u.Scheme == "http" || u.Scheme == "https" {
		return u.Scheme + "://" + u.Host
	}
	return u.Scheme + ":"
}

func (s *Server) renderError(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	w.WriteHeader(400)
	pageTmpl.Execute(w, map[string]any{"Error": msg})
}
