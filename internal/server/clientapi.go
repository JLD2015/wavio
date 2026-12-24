package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jld2015/wavio/internal/crypto"
	"github.com/jld2015/wavio/internal/ids"
	"github.com/jld2015/wavio/internal/jcs"
	"github.com/jld2015/wavio/internal/model"
	"github.com/jld2015/wavio/internal/webauthn"
	"github.com/jld2015/wavio/internal/webpush"
)

type clientCtx struct {
	Principal  string
	Device     string
	DeviceName string
	Status     string
	ClientID   string
	ClientName string
	KeyID      string
	JWK        string
	Version    string // of the protocol, as this request speaks it
}

type clientHandler func(w http.ResponseWriter, r *http.Request, c *clientCtx)

// clientAuth authenticates an app by its access token. A device whose key
// is not yet verified may only enroll its key, see itself and sign out.
func (s *Server) clientAuth(h clientHandler, needVerified bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok, ok := bearer(r)
		if !ok || !strings.HasPrefix(tok, "hat_") {
			w.Header().Set("WWW-Authenticate", `Bearer realm="hilp", resource_metadata="`+s.cfg.PublicURL+`/.well-known/oauth-authorization-server"`)
			problem(w, 401, "unauthorized", "sign in with OAuth and send Authorization: Bearer hat_...")
			return
		}
		var c clientCtx
		var exp, lastSeen string
		var kid, jwk sql.NullString
		err := s.db.QueryRowContext(r.Context(), `SELECT t.principal, t.device, t.expires, d.name, d.status, d.client_id, d.client_name, d.key_id, d.jwk, COALESCE(d.last_seen,'')
			FROM tokens t JOIN devices d ON d.id = t.device WHERE t.hash = ? AND t.kind = 'access'`, ids.Hash(tok)).
			Scan(&c.Principal, &c.Device, &exp, &c.DeviceName, &c.Status, &c.ClientID, &c.ClientName, &kid, &jwk, &lastSeen)
		if err != nil || parseTS(exp).Before(s.now()) || c.Status == "revoked" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="hilp", error="invalid_token"`)
			problem(w, 401, "unauthorized", "the access token is invalid or expired; refresh it")
			return
		}
		c.KeyID, c.JWK, c.Version = kid.String, jwk.String, r.Header.Get("HILP-Version")
		if needVerified && c.Status != "verified" {
			problem(w, 403, "device_unverified", "this device's key must be enrolled and verified from another device first")
			return
		}
		if parseTS(lastSeen).Before(s.now().Add(-5 * time.Minute)) {
			s.db.ExecContext(r.Context(), `UPDATE devices SET last_seen = ? WHERE id = ?`, ts(s.now()), c.Device)
		}
		h(w, r, &c)
	})
}

func (s *Server) clientMe(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	var name string
	s.db.QueryRowContext(r.Context(), `SELECT display_name FROM principals WHERE id = ?`, c.Principal).Scan(&name)
	writeJSON(w, 200, map[string]any{
		"principal": map[string]any{"id": c.Principal, "name": name},
		"device":    map[string]any{"id": c.Device, "name": c.DeviceName, "status": c.Status, "key_id": nullStr(c.KeyID), "client_id": c.ClientID, "passkey": s.devicePasskey(r.Context(), s.db, c.Device)},
		"server":    map[string]any{"url": s.cfg.PublicURL, "version": c.Version},
	})
}

// ---- Devices ----

type deviceView struct {
	ID         string           `json:"id"`
	Name       string           `json:"name"`
	ClientID   string           `json:"client_id"`
	ClientName string           `json:"client_name"`
	Status     string           `json:"status"`
	KeyID      *string          `json:"key_id"`
	JWK        *json.RawMessage `json:"jwk,omitempty"`
	Created    time.Time        `json:"created"`
	Verified   *time.Time       `json:"verified,omitempty"`
	VerifiedBy *string          `json:"verified_by,omitempty"`
	Revoked    *time.Time       `json:"revoked,omitempty"`
	LastSeen   *time.Time       `json:"last_seen,omitempty"`
	LastShown  *time.Time       `json:"last_shown,omitempty"`
	Current    bool             `json:"current"`
	// Passkey is the passkey registered from this device, if any: the PWA
	// uses it to know whether to offer registration.
	Passkey *passkeyRef `json:"passkey"`
}

type passkeyRef struct {
	CredentialID string `json:"credential_id"`
	KeyID        string `json:"key_id"`
	Status       string `json:"status"`
}

func (s *Server) devicePasskey(ctx context.Context, q queryer, device string) *passkeyRef {
	var p passkeyRef
	if err := q.QueryRowContext(ctx, `SELECT id, key_id, status FROM passkeys WHERE device = ? AND status != 'revoked' ORDER BY created_at DESC LIMIT 1`, device).
		Scan(&p.CredentialID, &p.KeyID, &p.Status); err != nil {
		return nil
	}
	return &p
}

func (s *Server) devices(ctx context.Context, q queryer, principal, current string) ([]deviceView, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, name, client_id, client_name, status, key_id, jwk, created_at, verified_at, verified_by, revoked_at, last_seen, last_shown FROM devices WHERE principal = ? ORDER BY created_at`, principal)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []deviceView{}
	for rows.Next() {
		var d deviceView
		var kid, jwk, va, vb, ra, ls, sh sql.NullString
		var ca string
		if err := rows.Scan(&d.ID, &d.Name, &d.ClientID, &d.ClientName, &d.Status, &kid, &jwk, &ca, &va, &vb, &ra, &ls, &sh); err != nil {
			return nil, err
		}
		d.Created = parseTS(ca)
		if kid.Valid {
			d.KeyID = &kid.String
			j := json.RawMessage(jwk.String)
			d.JWK = &j
		}
		d.Verified, d.Revoked, d.LastSeen, d.LastShown = optTS(va), optTS(ra), optTS(ls), optTS(sh)
		if vb.Valid {
			d.VerifiedBy = &vb.String
		}
		d.Current = d.ID == current
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		out[i].Passkey = s.devicePasskey(ctx, q, out[i].ID)
	}
	return out, nil
}

func optTS(n sql.NullString) *time.Time {
	if !n.Valid {
		return nil
	}
	t := parseTS(n.String)
	return &t
}

// clientEnrollKey registers the device's signing key: a P-256 key made in
// the Secure Enclave (iOS) or StrongBox/Keystore (Android) that needs
// biometrics for every use. The signature proves the app holds the key.
func (s *Server) clientEnrollKey(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	raw, p := readBody(w, r)
	if p != nil {
		writeProblem(w, p)
		return
	}
	var req struct {
		JWK       crypto.JWK `json:"jwk"`
		Signature string     `json:"signature"`
	}
	if p := decodeJSON(raw, &req); p != nil {
		writeProblem(w, p)
		return
	}
	pub, err := crypto.ParseJWK(req.JWK)
	if err != nil {
		problem(w, 422, "invalid", err.Error())
		return
	}
	kid := crypto.Thumbprint(req.JWK)
	msg, _ := model.DevicePayload(c.Version, "hilp.device.enroll", c.Principal, c.Device, kid)
	if !crypto.VerifyES256(pub, msg, req.Signature) {
		problem(w, 422, "bad_signature", "signature must be ES256 over the enroll payload")
		return
	}
	var out []deviceView
	err = s.withTx(r.Context(), func(t *txn) error {
		var status string
		var existing sql.NullString
		if err := t.QueryRowContext(t.ctx, `SELECT status, key_id FROM devices WHERE id = ?`, c.Device).Scan(&status, &existing); err != nil {
			return err
		}
		if existing.Valid {
			if existing.String == kid {
				return nil // idempotent
			}
			return &model.Problem{Status: 409, Code: "key_exists", Detail: "this device already has a key; sign in again as a new device to change it"}
		}
		first, err := t.firstDevice(c)
		if err != nil {
			return err
		}
		newStatus := "pending"
		var verifiedAt any
		var verifiedBy any
		if first {
			// The first device of a principal is trusted on first use.
			newStatus, verifiedAt, verifiedBy = "verified", ts(t.now), "first-device"
		}
		if _, err := t.ExecContext(t.ctx, `UPDATE devices SET jwk = ?, key_id = ?, status = ?, verified_at = ?, verified_by = ? WHERE id = ?`,
			crypto.MarshalJWK(req.JWK), kid, newStatus, verifiedAt, verifiedBy, c.Device); err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return &model.Problem{Status: 409, Code: "key_exists", Detail: "this key is registered to another device"}
			}
			return err
		}
		return t.principalEvent(c.Principal, "devices", c.Device, map[string]any{"enrolled": c.Device, "status": newStatus})
	})
	if !s.txError(w, err) {
		return
	}
	out, err = s.devices(r.Context(), s.db, c.Principal, c.Device)
	if err != nil {
		s.internal(w, err)
		return
	}
	for _, d := range out {
		if d.ID == c.Device {
			writeJSON(w, 200, d)
		}
	}
}

func (s *Server) clientDevices(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	ds, err := s.devices(r.Context(), s.db, c.Principal, c.Device)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"devices": ds})
}

func (s *Server) clientRenameDevice(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	raw, p := readBody(w, r)
	if p != nil {
		writeProblem(w, p)
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if p := decodeJSON(raw, &req); p != nil {
		writeProblem(w, p)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || utf8.RuneCountInString(name) > 64 {
		problem(w, 422, "invalid", "name is 1 to 64 characters")
		return
	}
	err := s.withTx(r.Context(), func(t *txn) error {
		res, err := t.ExecContext(t.ctx, `UPDATE devices SET name = ? WHERE id = ? AND principal = ?`, name, r.PathValue("id"), c.Principal)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return &model.Problem{Status: 404, Code: "not_found", Detail: "no such device"}
		}
		return t.principalEvent(c.Principal, "devices", c.Device, map[string]any{"renamed": r.PathValue("id")})
	})
	if s.txError(w, err) {
		w.WriteHeader(204)
	}
}

// clientVerifyDevice lets a verified device vouch for a pending one, by
// signing the new device's key id with its own key (after biometrics).
func (s *Server) clientVerifyDevice(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	raw, p := readBody(w, r)
	if p != nil {
		writeProblem(w, p)
		return
	}
	var req struct {
		Signature string              `json:"signature"`
		Proof     *webauthn.Assertion `json:"proof"`
	}
	if p := decodeJSON(raw, &req); p != nil {
		writeProblem(w, p)
		return
	}
	target := r.PathValue("id")
	err := s.withTx(r.Context(), func(t *txn) error {
		var status string
		var kid sql.NullString
		if err := t.QueryRowContext(t.ctx, `SELECT status, key_id FROM devices WHERE id = ? AND principal = ?`, target, c.Principal).Scan(&status, &kid); err != nil {
			return &model.Problem{Status: 404, Code: "not_found", Detail: "no such device"}
		}
		if !kid.Valid {
			// A PWA device is identified by the passkey it registered.
			if pk := s.devicePasskey(t.ctx, t, target); pk != nil {
				kid = sql.NullString{String: pk.KeyID, Valid: true}
			}
		}
		if status != "pending" || !kid.Valid {
			return &model.Problem{Status: 409, Code: "wrong_state", Detail: "only a pending device with a key or passkey can be verified"}
		}
		if req.Proof != nil {
			payload, _ := model.DevicePayload(c.Version, "hilp.device.verify", c.Principal, target, kid.String)
			if _, p := t.verifyPasskey(c.Principal, *req.Proof, payload); p != nil {
				return p
			}
		} else if p := verifyDeviceSig(c, "hilp.device.verify", target, kid.String, req.Signature); p != nil {
			return p
		}
		if err := t.activateDevice(c.Principal, target, c.Device); err != nil {
			return err
		}
		return t.principalEvent(c.Principal, "devices", c.Device, map[string]any{"verified": target})
	})
	if s.txError(w, err) {
		w.WriteHeader(204)
	}
}

func verifyDeviceSig(c *clientCtx, purpose, target, targetKid, sig string) *model.Problem {
	if c.JWK == "" {
		return &model.Problem{Status: 403, Code: "no_key", Detail: "this device has no key"}
	}
	var j crypto.JWK
	json.Unmarshal([]byte(c.JWK), &j)
	pub, err := crypto.ParseJWK(j)
	if err != nil {
		return &model.Problem{Status: 500, Code: "internal", Detail: "stored key unreadable"}
	}
	msg, _ := model.DevicePayload(c.Version, purpose, c.Principal, target, targetKid)
	if !crypto.VerifyES256(pub, msg, sig) {
		return &model.Problem{Status: 422, Code: "bad_signature", Detail: "signature must be ES256 by this device's key over the " + purpose + " payload"}
	}
	return nil
}

// clientRevokeDevice signs a device out for good. A device may always sign
// itself out; revoking another needs a verified device.
func (s *Server) clientRevokeDevice(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	target := r.PathValue("id")
	if target != c.Device && c.Status != "verified" {
		problem(w, 403, "device_unverified", "only a verified device can revoke another")
		return
	}
	err := s.withTx(r.Context(), func(t *txn) error {
		res, err := t.ExecContext(t.ctx, `UPDATE devices SET status = 'revoked', revoked_at = ? WHERE id = ? AND principal = ? AND status != 'revoked'`, ts(t.now), target, c.Principal)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return &model.Problem{Status: 404, Code: "not_found", Detail: "no such active device"}
		}
		t.ExecContext(t.ctx, `DELETE FROM tokens WHERE device = ?`, target)
		t.ExecContext(t.ctx, `DELETE FROM pushers WHERE device = ?`, target)
		// Signing out keeps the passkey, which is what signs the person in
		// again; removing a device (a lost phone) revokes it. A pending passkey
		// was never vouched for, so it goes either way.
		keep := target == c.Device && r.URL.Query().Get("keep_passkeys") == "true"
		t.ExecContext(t.ctx, `UPDATE passkeys SET status = 'revoked', revoked_at = ? WHERE device = ? AND status != 'revoked' AND (status = 'pending' OR NOT ?)`, ts(t.now), target, keep)
		return t.principalEvent(c.Principal, "devices", c.Device, map[string]any{"revoked": target})
	})
	if s.txError(w, err) {
		w.WriteHeader(204)
	}
}

// ---- Sync ----

func visible(a *askRow) bool {
	return a.MergedInto == "" && a.State != model.Submitted && a.State != model.Held
}

// sees is visible for this app: one that speaks 2027-01 can't show an Ask made
// under 2.0.
func (c *clientCtx) sees(a *askRow) bool {
	return visible(a) && (!a.v2() || c.Version == model.Version2)
}

// clientSync returns what changed since the cursor: Asks (as current views),
// and settings, devices, agents and policies when they changed. With
// timeout, it long-polls up to that many seconds.
func (s *Server) clientSync(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	sinceStr := r.URL.Query().Get("since")
	since, ok := parseCursor(sinceStr)
	if !ok {
		problem(w, 400, "bad_cursor", "since is a cursor from an earlier sync, or empty")
		return
	}
	timeout := clampInt(r.URL.Query().Get("timeout"), 0, 0, 60)
	deadline := time.Now().Add(time.Duration(timeout) * time.Second)
	ctx := r.Context()
	for {
		wake := s.waiters.wait("p:" + c.Principal)
		out, changed, err := s.buildSync(ctx, c, since, sinceStr == "")
		if err != nil {
			s.internal(w, err)
			return
		}
		if changed || timeout == 0 || !waitFor(ctx, wake, deadline) {
			writeJSON(w, 200, out)
			return
		}
		since, _ = parseCursor(out["cursor"].(string))
	}
}

func (s *Server) buildSync(ctx context.Context, c *clientCtx, since int64, initial bool) (map[string]any, bool, error) {
	const page = 500
	out := map[string]any{}
	var maxSeq int64
	s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM events WHERE principal = ?`, c.Principal).Scan(&maxSeq)
	askIDs := []string{}
	flags := map[string]bool{}
	cursor := since
	more := false
	if initial {
		rows, err := queryAsks(ctx, s.db, `principal = ? AND merged_into IS NULL AND (state IN ('delivered','seen','answered','input_required') OR (state IN ('resolved','expired','withdrawn') AND updated_at >= ?)) ORDER BY seq`,
			c.Principal, ts(s.now().Add(-7*24*time.Hour)))
		if err != nil {
			return nil, false, err
		}
		for _, a := range rows {
			askIDs = append(askIDs, a.ID)
		}
		for _, f := range []string{"settings", "devices", "agents", "policies"} {
			flags[f] = true
		}
		cursor = maxSeq
	} else {
		evs, err := queryEvents(ctx, s.db, `principal = ? AND seq > ? ORDER BY seq LIMIT ?`, c.Principal, since, page+1)
		if err != nil {
			return nil, false, err
		}
		if len(evs) > page {
			evs, more = evs[:page], true
		}
		seen := map[string]bool{}
		for _, e := range evs {
			cursor = e.Seq
			if e.Ask != "" {
				if !seen[e.Ask] {
					seen[e.Ask] = true
					askIDs = append(askIDs, e.Ask)
				}
				// A policy may come from a response.
				if e.Type == "response" {
					flags["policies"] = true
				}
				continue
			}
			flags[e.Type] = true
		}
	}
	asks := []any{}
	for _, id := range askIDs {
		a, err := loadAsk(ctx, s.db, id)
		if err != nil {
			return nil, false, err
		}
		if !c.sees(a) {
			continue
		}
		v, err := s.clientView(ctx, s.db, c, a, false)
		if err != nil {
			return nil, false, err
		}
		asks = append(asks, v)
	}
	out["asks"] = asks
	changed := len(asks) > 0
	if flags["settings"] {
		st, err := s.loadSettings(ctx, c.Principal)
		if err != nil {
			return nil, false, err
		}
		out["settings"] = c.settings(st)
		changed = true
	}
	if flags["devices"] {
		ds, err := s.devices(ctx, s.db, c.Principal, c.Device)
		if err != nil {
			return nil, false, err
		}
		out["devices"] = ds
		changed = true
	}
	if flags["agents"] {
		ag, err := s.agentsFor(ctx, c)
		if err != nil {
			return nil, false, err
		}
		out["agents"] = ag
		changed = true
	}
	if flags["policies"] {
		ps, err := s.policies(ctx, c.Principal)
		if err != nil {
			return nil, false, err
		}
		out["policies"] = ps
		changed = true
	}
	out["cursor"] = strconv.FormatInt(cursor, 10)
	out["more"] = more
	out["counts"] = map[string]int{"open": s.openCount(ctx, c.Principal)}
	// The cursor can move past events the app does not see (held Asks), and
	// that is not a change worth waking for.
	return out, changed || more, nil
}

func (s *Server) clientListAsks(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	q := r.URL.Query()
	where := `principal = ? AND merged_into IS NULL AND state NOT IN ('submitted','held')`
	args := []any{c.Principal}
	if c.Version != model.Version2 {
		where += ` AND proto = ?`
		args = append(args, model.Version)
	}
	switch q.Get("state") {
	case "", "open":
		where += ` AND state IN ('delivered','seen','answered','input_required')`
	case "closed":
		where += ` AND state IN ('resolved','expired','withdrawn')`
	case "all":
	default:
		problem(w, 400, "invalid", "state is open, closed or all")
		return
	}
	if t := q.Get("topic"); t != "" {
		// A literal prefix match: LIKE would treat "_" and "%" as wildcards.
		where += ` AND (topic = ? OR substr(topic, 1, length(?) + 1) = ? || '/')`
		args = append(args, t, t, t)
	}
	if b, ok := parseCursor(q.Get("before")); ok && b > 0 {
		where += ` AND seq < ?`
		args = append(args, b)
	}
	limit := clampInt(q.Get("limit"), 50, 1, 200)
	rows, err := queryAsks(r.Context(), s.db, where+` ORDER BY seq DESC LIMIT ?`, append(args, limit+1)...)
	if err != nil {
		s.internal(w, err)
		return
	}
	out := map[string]any{}
	if len(rows) > limit {
		rows = rows[:limit]
		out["before"] = strconv.FormatInt(rows[len(rows)-1].Seq, 10)
	}
	views := []any{}
	for _, a := range rows {
		v, err := s.clientView(r.Context(), s.db, c, a, false)
		if err != nil {
			s.internal(w, err)
			return
		}
		views = append(views, v)
	}
	out["asks"] = views
	writeJSON(w, 200, out)
}

func (s *Server) clientAsk(ctx context.Context, q queryer, c *clientCtx, id string) (*askRow, error) {
	a, err := loadAsk(ctx, q, id)
	if err != nil || a.Principal != c.Principal || !visible(a) {
		return nil, &model.Problem{Status: 404, Code: "not_found", Detail: "no such Ask"}
	}
	if !c.sees(a) {
		return nil, &model.Problem{Status: 404, Code: "not_found", Detail: "This needs the new version of Wavio: close the app and open it again."}
	}
	return a, nil
}

func (s *Server) clientGetAsk(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	a, err := s.clientAsk(r.Context(), s.db, c, r.PathValue("id"))
	if !s.txError(w, err) {
		return
	}
	v, err := s.clientView(r.Context(), s.db, c, a, true)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) clientSeen(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	err := s.withTx(r.Context(), func(t *txn) error {
		a, err := s.clientAsk(t.ctx, t, c, r.PathValue("id"))
		if err != nil {
			return err
		}
		// Opening it is what a critical Ask repeats itself for.
		if err := t.setRepeat(a, 0, false); err != nil || a.State != model.Delivered {
			return err
		}
		if _, err := t.event(a, "", "state", c.Principal, map[string]any{"device": c.Device}, model.Seen); err != nil {
			return err
		}
		return t.mirror(a, model.Seen)
	})
	if s.txError(w, err) {
		w.WriteHeader(204)
	}
}

// clientFields is the part of a Response the app chose, for idempotency.
func clientFields(r *model.Response) string {
	b, _ := jcs.Marshal(map[string]any{"id": r.ID, "follow_up": r.FollowUp, "outcome": r.Outcome, "value": rawOrNil(r.Value),
		"standing_rule": r.StandingRule, "at": r.At.UTC().Format(time.RFC3339Nano)})
	return string(b)
}

func rawOrNil(b json.RawMessage) any {
	if len(bytes.TrimSpace(b)) == 0 {
		return nil
	}
	return b
}

// clientRespond records the principal's Response. PUT is idempotent by the
// response id, so an app can queue an answer offline and send it later.
func (s *Server) clientRespond(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	raw, p := readBody(w, r)
	if p != nil {
		writeProblem(w, p)
		return
	}
	s.respondLegacy(w, r, c, raw)
}

// respondLegacy takes a response in the 2027-01 form: from a 2027-01 app, and
// from a 2.0 app to an approval that was made under 2027-01.
func (s *Server) respondLegacy(w http.ResponseWriter, r *http.Request, c *clientCtx, raw []byte) {
	var resp model.Response
	if p := decodeJSON(raw, &resp); p != nil {
		writeProblem(w, p)
		return
	}
	rid := r.PathValue("rid")
	if (resp.ID != "" && resp.ID != rid) || (resp.Ask != "" && resp.Ask != r.PathValue("id")) {
		problem(w, 422, "invalid", "the ids in the path and the body differ")
		return
	}
	resp.ID, resp.Ask = rid, r.PathValue("id")
	resp.Revision, resp.Note, resp.Always, resp.Until, resp.Replaces, resp.Signed = 0, "", "", nil, "", ""
	if resp.StandingRule != nil && c.Version == model.Version2 {
		problem(w, 422, "invalid", "an Ask made under 2027-01 takes no new rule")
		return
	}
	var out any
	status := 201
	err := s.withTx(r.Context(), func(t *txn) error {
		a, err := s.clientAsk(t.ctx, t, c, resp.Ask)
		if err != nil {
			return err
		}
		if prior, err := queryEvents(t.ctx, t, `id = ?`, rid); err != nil {
			return err
		} else if len(prior) > 0 {
			var old model.Response
			json.Unmarshal(prior[0].Body, &old)
			if prior[0].Ask != a.ID || prior[0].Type != "response" || clientFields(&old) != clientFields(&resp) {
				return &model.Problem{Status: 422, Code: "idempotency_mismatch", Detail: "a response with this id exists with a different body"}
			}
			status = 200
			out, err = s.clientView(t.ctx, t, c, a, false)
			return err
		}
		if !a.Expires.After(t.now) {
			return &model.Problem{Status: 409, Code: "expired", Detail: "the Ask has expired"}
		}
		if !model.Answerable(a.State) {
			code := "not_answerable"
			if a.State == model.Answered {
				code = "already_answered"
			}
			return &model.Problem{Status: 409, Code: code, Detail: "the Ask is " + a.State}
		}
		v, err := s.view(t.ctx, t, a, false, true)
		if err != nil {
			return err
		}
		spec := v.Answer
		if a.State == model.InputRequired {
			if v.FollowUp == nil || resp.FollowUp != v.FollowUp.ID {
				return &model.Problem{Status: 422, Code: "invalid", Detail: "answer the current follow-up: set follow_up to its id"}
			}
			spec = v.FollowUp.Answer
		} else if resp.FollowUp != "" {
			return &model.Problem{Status: 422, Code: "invalid", Detail: "there is no follow-up to answer"}
		}
		if err := t.recordLegacy(c, a, &v.Ask, spec, &resp, ""); err != nil {
			return err
		}
		out, err = s.clientView(t.ctx, t, c, a, false)
		return err
	})
	if s.txError(w, err) {
		writeJSON(w, status, out)
	}
}

// recordLegacy checks a response to a 2027-01 Ask and records it, for every
// agent whose Ask was merged into this one too.
func (t *txn) recordLegacy(c *clientCtx, a *askRow, ask *model.Ask, spec *model.AnswerSpec, resp *model.Response, hash string) error {
	if p := model.ValidateResponse(resp, spec, t.now, a.Expires); p != nil {
		return p
	}
	resp.Assurance = "A1"
	if resp.Proof != nil && resp.Proof.Type == "webauthn" {
		msg, err := model.SigningPayload(c.Principal, ask, resp)
		if err != nil {
			return err
		}
		pk, p := t.verifyPasskey(c.Principal, assertion(resp.Proof), msg)
		if p != nil {
			return p
		}
		resp.Proof.KeyID = pk.KeyID
		resp.Assurance = "A2"
	} else if resp.Proof != nil {
		if resp.Proof.KeyID != c.KeyID {
			return &model.Problem{Status: 422, Code: "bad_signature", Detail: "proof.key_id is not this device's key"}
		}
		var j crypto.JWK
		json.Unmarshal([]byte(c.JWK), &j)
		pub, err := crypto.ParseJWK(j)
		if err != nil {
			return err
		}
		msg, err := model.SigningPayload(c.Principal, ask, resp)
		if err != nil {
			return err
		}
		if !crypto.VerifyES256(pub, msg, resp.Proof.Signature) {
			return &model.Problem{Status: 422, Code: "bad_signature", Detail: "the signature does not match the response payload"}
		}
		resp.Assurance = "A2"
	}
	if a.Assurance == "A2" && resp.Outcome == "answered" && resp.Assurance != "A2" {
		return &model.Problem{Status: 422, Code: "assurance_required", Detail: "this approval needs a passkey or device-key signature (A2)"}
	}
	if err := t.record(c, a, resp, hash); err != nil {
		return err
	}
	rule := func(agent, topic string) error {
		if resp.StandingRule == nil {
			return nil
		}
		_, err := t.ExecContext(t.ctx, `INSERT INTO policies (id, principal, agent, topic, text, response, created_at) VALUES (?,?,?,?,?,?,?)`,
			ids.Short("pol_"), c.Principal, agent, topic, resp.StandingRule.Text, resp.ID, ts(t.now))
		return err
	}
	topic := a.Topic
	if resp.StandingRule != nil && resp.StandingRule.Topic != "" {
		topic = resp.StandingRule.Topic
	}
	if err := rule(a.Agent, topic); err != nil {
		return err
	}
	secs, err := t.secondaries(a)
	if err != nil {
		return err
	}
	for _, sec := range secs {
		if model.Terminal(sec.State) || sec.State == model.Answered {
			continue
		}
		if _, err := t.event(sec, "", "response", c.Principal, resp, a.State); err != nil {
			return err
		}
		if err := rule(sec.Agent, sec.Topic); err != nil {
			return err
		}
	}
	return nil
}

// ---- Settings, agents, policies ----

func (s *Server) loadSettings(ctx context.Context, principal string) (Settings, error) {
	var raw string
	if err := s.db.QueryRowContext(ctx, `SELECT settings FROM principals WHERE id = ?`, principal).Scan(&raw); err != nil {
		return Settings{}, err
	}
	return parseSettings(raw), nil
}

func (s *Server) clientGetSettings(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	st, err := s.loadSettings(r.Context(), c.Principal)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, 200, c.settings(st))
}

func (c *clientCtx) settings(st Settings) any {
	if c.Version == model.Version2 {
		return st.as2()
	}
	return st
}

func (s *Server) agentsFor(ctx context.Context, c *clientCtx) (any, error) {
	if c.Version == model.Version2 {
		return s.agents2(ctx, c.Principal)
	}
	return s.grants(ctx, c.Principal)
}

func (s *Server) clientPutSettings(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	raw, p := readBody(w, r)
	if p != nil {
		writeProblem(w, p)
		return
	}
	// daily_limit is accepted and ignored: there is no daily limit any more,
	// and apps that cached the old settings still send it.
	var in struct {
		Settings
		DailyLimit json.RawMessage `json:"daily_limit"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		problem(w, 400, "bad_json", err.Error())
		return
	}
	st := in.Settings
	if err := st.validate(); err != nil {
		problem(w, 422, "invalid", err.Error())
		return
	}
	b, _ := json.Marshal(st)
	err := s.withTx(r.Context(), func(t *txn) error {
		// "Critical breaks quiet hours" is now a switch on each agent. The old
		// setting turns them all.
		if was, err := t.settings(c.Principal); err != nil {
			return err
		} else if on := st.BreaksThrough("critical"); on != was.BreaksThrough("critical") {
			if _, err := t.ExecContext(t.ctx, `UPDATE grants SET may_interrupt = ? WHERE principal = ?`, on, c.Principal); err != nil {
				return err
			}
		}
		if _, err := t.ExecContext(t.ctx, `UPDATE principals SET settings = ? WHERE id = ?`, string(b), c.Principal); err != nil {
			return err
		}
		return t.principalEvent(c.Principal, "settings", c.Device, map[string]any{})
	})
	if s.txError(w, err) {
		writeJSON(w, 200, st)
	}
}

type grantView struct {
	Agent   AgentInfo `json:"agent"`
	Allowed bool      `json:"allowed"`
	Enabled bool      `json:"enabled"`
}

func (s *Server) grants(ctx context.Context, principal string) ([]grantView, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT g.agent, a.display_name, g.allowed, a.enabled FROM grants g JOIN agents a ON a.id = g.agent WHERE g.principal = ? ORDER BY g.agent`, principal)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []grantView{}
	for rows.Next() {
		var g grantView
		rows.Scan(&g.Agent.ID, &g.Agent.Name, &g.Allowed, &g.Enabled)
		g.Agent.Operator = model.Operator(g.Agent.ID)
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Server) clientAgents(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	g, err := s.agentsFor(r.Context(), c)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"agents": g})
}

// clientPatchAgent lets the principal stop an agent from asking.
func (s *Server) clientPatchAgent(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	raw, p := readBody(w, r)
	if p != nil {
		writeProblem(w, p)
		return
	}
	var req map[string]json.RawMessage
	if p := decodeJSON(raw, &req); p != nil {
		writeProblem(w, p)
		return
	}
	id, _ := url.PathUnescape(r.PathValue("id"))
	err := s.withTx(r.Context(), func(t *txn) error {
		var n int
		t.QueryRowContext(t.ctx, `SELECT COUNT(*) FROM grants WHERE principal = ? AND agent = ?`, c.Principal, id).Scan(&n)
		if n == 0 {
			return &model.Problem{Status: 404, Code: "not_found", Detail: "no such agent"}
		}
		for k, v := range req {
			switch k {
			case "allowed", "may_interrupt":
				var b *bool
				if json.Unmarshal(v, &b) != nil || b == nil {
					return &model.Problem{Status: 422, Code: "invalid", Detail: k + " is a boolean"}
				}
				if _, err := t.ExecContext(t.ctx, `UPDATE grants SET `+k+` = ? WHERE principal = ? AND agent = ?`, *b, c.Principal, id); err != nil {
					return err
				}
			case "daily_limit":
				// Ignored: there is no daily limit any more (old apps may still send it).
			default:
				return &model.Problem{Status: 422, Code: "invalid", Detail: "only allowed and may_interrupt can change"}
			}
		}
		return t.principalEvent(c.Principal, "agents", c.Device, map[string]any{"changed": id})
	})
	if !s.txError(w, err) {
		return
	}
	if c.Version == model.Version2 {
		g, _ := s.agents2(r.Context(), c.Principal)
		for _, x := range g {
			if x.ID == id {
				writeJSON(w, 200, x)
			}
		}
		return
	}
	g, _ := s.grants(r.Context(), c.Principal)
	for _, x := range g {
		if x.Agent.ID == id {
			writeJSON(w, 200, x)
		}
	}
}

func (s *Server) policies(ctx context.Context, principal string) ([]map[string]any, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, agent, topic, text, response, created_at FROM policies WHERE principal = ? AND revoked_at IS NULL ORDER BY created_at`, principal)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, agent, topic, text, resp, at string
		rows.Scan(&id, &agent, &topic, &text, &resp, &at)
		out = append(out, map[string]any{"id": id, "agent": agent, "topic": topic, "text": text, "response": resp, "created": parseTS(at)})
	}
	return out, rows.Err()
}

func (s *Server) clientPolicies(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	ps, err := s.policies(r.Context(), c.Principal)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"policies": ps})
}

func (s *Server) clientDeletePolicy(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	err := s.withTx(r.Context(), func(t *txn) error {
		res, err := t.ExecContext(t.ctx, `UPDATE policies SET revoked_at = ? WHERE id = ? AND principal = ? AND revoked_at IS NULL`, ts(t.now), r.PathValue("id"), c.Principal)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return &model.Problem{Status: 404, Code: "not_found", Detail: "no such policy"}
		}
		return t.principalEvent(c.Principal, "policies", c.Device, map[string]any{"revoked": r.PathValue("id")})
	})
	if s.txError(w, err) {
		w.WriteHeader(204)
	}
}

// ---- Pushers ----

func (s *Server) clientPushers(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	rows, err := s.db.QueryContext(r.Context(), `SELECT id, kind, app_id, pushkey, url, data, created_at FROM pushers WHERE device = ? ORDER BY created_at`, c.Device)
	if err != nil {
		s.internal(w, err)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, kind, app, key, u, data, at string
		rows.Scan(&id, &kind, &app, &key, &u, &data, &at)
		out = append(out, map[string]any{"id": id, "kind": kind, "app_id": app, "pushkey": key, "url": u, "data": json.RawMessage(data), "created": parseTS(at)})
	}
	writeJSON(w, 200, map[string]any{"pushers": out})
}

// clientPutPusher registers (or refreshes) where this device gets wake-ups:
// a push gateway for APNs or FCM, or a UnifiedPush endpoint.
func (s *Server) clientPutPusher(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	raw, p := readBody(w, r)
	if p != nil {
		writeProblem(w, p)
		return
	}
	var req struct {
		Kind    string `json:"kind"`
		AppID   string `json:"app_id"`
		Pushkey string `json:"pushkey"`
		URL     string `json:"url"`
		Keys    *struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
		Data json.RawMessage `json:"data"`
	}
	if p := decodeJSON(raw, &req); p != nil {
		writeProblem(w, p)
		return
	}
	if c.Version == model.Version2 && req.Kind != "webpush" {
		problem(w, 422, "invalid", "kind is webpush")
		return
	}
	switch req.Kind {
	case "webpush":
		if req.Keys == nil {
			problem(w, 422, "invalid", "a webpush pusher needs keys.p256dh and keys.auth from the PushSubscription")
			return
		}
		sub := webpush.Subscription{Endpoint: req.URL, P256dh: req.Keys.P256dh, Auth: req.Keys.Auth}
		if err := sub.Check(); err != nil {
			problem(w, 422, "invalid", err.Error())
			return
		}
		req.Data, _ = json.Marshal(map[string]string{"p256dh": req.Keys.P256dh, "auth": req.Keys.Auth})
		req.Pushkey = req.URL
		if req.AppID == "" {
			req.AppID = "hilp-pwa"
		}
	case "unifiedpush":
		if req.Pushkey == "" {
			req.Pushkey = req.URL
		}
	case "gateway":
	default:
		problem(w, 422, "invalid", "kind is webpush, unifiedpush or gateway")
		return
	}
	if req.AppID == "" || len(req.AppID) > 128 || req.Pushkey == "" || len(req.Pushkey) > 1024 {
		problem(w, 422, "invalid", "app_id and pushkey are required")
		return
	}
	u, err := url.Parse(req.URL)
	if err != nil || u.Host == "" || !(u.Scheme == "https" || (s.cfg.Dev && u.Scheme == "http")) {
		problem(w, 422, "invalid", "url must be https")
		return
	}
	if len(req.Data) == 0 {
		req.Data = json.RawMessage("{}")
	}
	if len(req.Data) > 4096 || req.Data[0] != '{' || req.Kind == "webpush" && req.Keys == nil {
		problem(w, 422, "invalid", "data is a small JSON object")
		return
	}
	id := ids.Short("psh_")
	err = s.withTx(r.Context(), func(t *txn) error {
		_, err := t.ExecContext(t.ctx, `INSERT INTO pushers (id, principal, device, kind, app_id, pushkey, url, data, created_at) VALUES (?,?,?,?,?,?,?,?,?)
			ON CONFLICT (device, app_id, pushkey) DO UPDATE SET kind = excluded.kind, url = excluded.url, data = excluded.data`,
			id, c.Principal, c.Device, req.Kind, req.AppID, req.Pushkey, req.URL, string(req.Data), ts(t.now))
		if err != nil {
			return err
		}
		// One device keeps one pusher per app: a new token replaces the old.
		_, err = t.ExecContext(t.ctx, `DELETE FROM pushers WHERE device = ? AND app_id = ? AND pushkey != ?`, c.Device, req.AppID, req.Pushkey)
		return err
	})
	if !s.txError(w, err) {
		return
	}
	s.db.QueryRowContext(r.Context(), `SELECT id FROM pushers WHERE device = ? AND app_id = ? AND pushkey = ?`, c.Device, req.AppID, req.Pushkey).Scan(&id)
	writeJSON(w, 200, map[string]any{"id": id, "kind": req.Kind, "app_id": req.AppID, "pushkey": req.Pushkey, "url": req.URL, "data": req.Data})
}

func (s *Server) clientDeletePusher(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	res, err := s.db.ExecContext(r.Context(), `DELETE FROM pushers WHERE id = ? AND device = ?`, r.PathValue("id"), c.Device)
	if err != nil {
		s.internal(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		problem(w, 404, "not_found", "no such pusher")
		return
	}
	w.WriteHeader(204)
}
