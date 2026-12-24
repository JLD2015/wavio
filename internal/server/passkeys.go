package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jld2015/wavio/internal/crypto"
	"github.com/jld2015/wavio/internal/ids"
	"github.com/jld2015/wavio/internal/model"
	"github.com/jld2015/wavio/internal/webauthn"
)

// rp is the WebAuthn relying party: the server's own host and origin, which
// is where the PWA is served from.
func (s *Server) rp() webauthn.RP {
	u, _ := url.Parse(s.cfg.PublicURL)
	return webauthn.RP{ID: u.Hostname(), Origin: u.Scheme + "://" + u.Host}
}

// pwaClientID is the first-party PWA's OAuth client id; the server serves
// its metadata itself, since it names the server's own host.
func (s *Server) pwaClientID() string { return s.cfg.PublicURL + "/app/client.json" }

func (s *Server) pwaMetadata() *ClientMetadata {
	return &ClientMetadata{ClientID: s.pwaClientID(), ClientName: "Wavio", ClientURI: s.cfg.PublicURL + "/app/",
		RedirectURIs: []string{s.cfg.PublicURL + "/app/callback"}}
}

func (s *Server) handlePWAMetadata(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, 200, s.pwaMetadata())
}

// regChallenge is stateless: 16 random bytes, the time, and a MAC binding
// them to the principal and device, valid for 5 minutes.
func (s *Server) regChallenge(c *clientCtx, now time.Time) string {
	b := make([]byte, 24, 40)
	rand.Read(b[:16])
	binary.BigEndian.PutUint64(b[16:24], uint64(now.Unix()))
	mac, _ := base64.RawURLEncoding.DecodeString(crypto.MAC(s.formKey, "webauthn.create\x00"+c.Principal+"\x00"+c.Device+"\x00"+string(b)))
	return base64.RawURLEncoding.EncodeToString(append(b, mac[:16]...))
}

func (s *Server) checkRegChallenge(c *clientCtx, ch string, now time.Time) bool {
	b, err := webauthn.Decode(ch)
	if err != nil || len(b) != 40 {
		return false
	}
	mac, _ := base64.RawURLEncoding.DecodeString(crypto.MAC(s.formKey, "webauthn.create\x00"+c.Principal+"\x00"+c.Device+"\x00"+string(b[:24])))
	issued := time.Unix(int64(binary.BigEndian.Uint64(b[16:24])), 0)
	return subtle.ConstantTimeCompare(mac[:16], b[24:]) == 1 && now.Sub(issued) < 5*time.Minute && now.Sub(issued) > -time.Minute
}

func userHandle(principal string) string {
	sum := ids.Hash(principal) // hex SHA-256, so the handle reveals nothing
	return base64.RawURLEncoding.EncodeToString([]byte(sum[:32]))
}

// clientPasskeyOptions returns PublicKeyCredentialCreationOptionsJSON for
// navigator.credentials.create().
func (s *Server) clientPasskeyOptions(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	var name string
	s.db.QueryRowContext(r.Context(), `SELECT display_name FROM principals WHERE id = ?`, c.Principal).Scan(&name)
	if name == "" {
		name = c.Principal
	}
	exclude := []map[string]any{}
	rows, err := s.db.QueryContext(r.Context(), `SELECT id FROM passkeys WHERE principal = ? AND status != 'revoked'`, c.Principal)
	if err != nil {
		s.internal(w, err)
		return
	}
	for rows.Next() {
		var id string
		rows.Scan(&id)
		exclude = append(exclude, map[string]any{"type": "public-key", "id": id})
	}
	rows.Close()
	rp := s.rp()
	writeJSON(w, 200, map[string]any{"publicKey": map[string]any{
		"challenge":              s.regChallenge(c, s.now()),
		"rp":                     map[string]string{"id": rp.ID, "name": "Wavio"},
		"user":                   map[string]string{"id": userHandle(c.Principal), "name": c.Principal, "displayName": name},
		"pubKeyCredParams":       []map[string]any{{"type": "public-key", "alg": -7}},
		"authenticatorSelection": map[string]any{"residentKey": "required", "requireResidentKey": true, "userVerification": "required"},
		"attestation":            "none",
		"excludeCredentials":     exclude,
		"timeout":                300000,
	}})
}

// clientRegisterPasskey stores a new passkey. On the principal's first
// device it is trusted at once; from a verified device it is active once an
// existing credential vouches for it (a passkey assertion, or a native app's
// device key, over the hilp.passkey.add payload); from any other device it
// waits, with the device, for approval.
func (s *Server) clientRegisterPasskey(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	raw, p := readBody(w, r)
	if p != nil {
		writeProblem(w, p)
		return
	}
	var req struct {
		Credential webauthn.RegistrationJSON `json:"credential"`
		Name       string                    `json:"name"`
		// From a verified device: proof by an existing credential that the
		// person, not only a bearer token, adds this passkey (W-14).
		Proof     *webauthn.Assertion `json:"proof"`
		Signature string              `json:"signature"`
	}
	if p := decodeJSON(raw, &req); p != nil {
		writeProblem(w, p)
		return
	}
	cd, _ := webauthn.Decode(req.Credential.Response.ClientDataJSON)
	var cdv struct {
		Challenge string `json:"challenge"`
	}
	json.Unmarshal(cd, &cdv)
	if !s.checkRegChallenge(c, cdv.Challenge, s.now()) {
		problem(w, 422, "bad_challenge", "the challenge is not one this server issued to this device in the last 5 minutes")
		return
	}
	cred, err := s.rp().VerifyRegistration(req.Credential, cdv.Challenge)
	if err != nil {
		problem(w, 422, "bad_credential", err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = c.DeviceName
	}
	err = s.withTx(r.Context(), func(t *txn) error {
		first, err := t.firstDevice(c)
		if err != nil {
			return err
		}
		status := "pending"
		var activated any
		switch {
		case c.Status == "verified":
			kid := crypto.Thumbprint(cred.JWK)
			switch {
			case req.Proof != nil:
				payload, _ := model.DevicePayload(c.Version, "hilp.passkey.add", c.Principal, c.Device, kid)
				if _, p := t.verifyPasskey(c.Principal, *req.Proof, payload); p != nil {
					return p
				}
			case req.Signature != "" && c.JWK != "":
				if p := verifyDeviceSig(c, "hilp.passkey.add", c.Device, kid, req.Signature); p != nil {
					return p
				}
			default:
				return &model.Problem{Status: 403, Code: "proof_required", Detail: "a verified device adds a passkey only with a proof by an existing passkey (or its device key) over the hilp.passkey.add payload"}
			}
			status, activated = "active", ts(t.now)
		case first:
			// The principal's first device is trusted on first use.
			status, activated = "active", ts(t.now)
			if _, err := t.ExecContext(t.ctx, `UPDATE devices SET status = 'verified', verified_at = ?, verified_by = 'first-device' WHERE id = ?`, ts(t.now), c.Device); err != nil {
				return err
			}
		default:
			if _, err := t.ExecContext(t.ctx, `UPDATE devices SET status = 'pending' WHERE id = ? AND status = 'new'`, c.Device); err != nil {
				return err
			}
		}
		if _, err := t.ExecContext(t.ctx, `INSERT INTO passkeys (id, principal, device, name, jwk, key_id, sign_count, status, created_at, activated_at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
			cred.ID, c.Principal, c.Device, name, crypto.MarshalJWK(cred.JWK), crypto.Thumbprint(cred.JWK), cred.SignCount, status, ts(t.now), activated); err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return &model.Problem{Status: 409, Code: "key_exists", Detail: "this passkey is already registered"}
			}
			return err
		}
		return t.principalEvent(c.Principal, "devices", c.Device, map[string]any{"passkey": cred.ID, "status": status})
	})
	if !s.txError(w, err) {
		return
	}
	s.writeOwnDevice(w, r, c)
}

func (s *Server) writeOwnDevice(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	ds, err := s.devices(r.Context(), s.db, c.Principal, c.Device)
	if err != nil {
		s.internal(w, err)
		return
	}
	for _, d := range ds {
		if d.ID == c.Device {
			writeJSON(w, 200, d)
			return
		}
	}
}

type passkeyRow struct {
	ID, Principal, Device, Name, JWK, KeyID, Status string
	SignCount                                       uint32
}

func loadPasskey(ctx context.Context, q queryer, id string) (*passkeyRow, error) {
	var p passkeyRow
	err := q.QueryRowContext(ctx, `SELECT id, principal, device, name, jwk, key_id, status, sign_count FROM passkeys WHERE id = ?`, strings.TrimRight(id, "=")).
		Scan(&p.ID, &p.Principal, &p.Device, &p.Name, &p.JWK, &p.KeyID, &p.Status, &p.SignCount)
	return &p, err
}

// verifyPasskey checks a WebAuthn assertion by one of the principal's active
// passkeys over payload, and advances its counter. It returns the passkey.
func (t *txn) verifyPasskey(principal string, as webauthn.Assertion, payload []byte) (*passkeyRow, *model.Problem) {
	pk, err := loadPasskey(t.ctx, t, as.CredentialID)
	if err != nil || pk.Principal != principal || pk.Status != "active" {
		return nil, &model.Problem{Status: 422, Code: "bad_signature", Detail: "not an active passkey of this principal"}
	}
	return t.verifyPasskeyChallenge(pk, as, webauthn.Challenge(payload))
}

// verifyPasskeyChallenge checks an assertion by pk over challenge, and
// advances its counter. The caller has checked whose passkey it is and that
// it is active.
func (t *txn) verifyPasskeyChallenge(pk *passkeyRow, as webauthn.Assertion, challenge string) (*passkeyRow, *model.Problem) {
	n, p := t.assertionCount(pk, as, challenge, pk.SignCount)
	if p != nil {
		return nil, p
	}
	t.ExecContext(t.ctx, `UPDATE passkeys SET sign_count = ? WHERE id = ?`, n, pk.ID)
	return pk, nil
}

// checkAssertion checks a signature that was accepted before.
func (t *txn) checkAssertion(pk *passkeyRow, as webauthn.Assertion, challenge string) *model.Problem {
	_, p := t.assertionCount(pk, as, challenge, 0)
	return p
}

func (t *txn) assertionCount(pk *passkeyRow, as webauthn.Assertion, challenge string, count uint32) (uint32, *model.Problem) {
	var j crypto.JWK
	json.Unmarshal([]byte(pk.JWK), &j)
	pub, err := crypto.ParseJWK(j)
	if err != nil {
		return 0, &model.Problem{Status: 500, Code: "internal", Detail: "stored passkey unreadable"}
	}
	n, err := t.s.rp().VerifyAssertion(as, pub, challenge, count)
	if err != nil {
		return 0, &model.Problem{Status: 422, Code: "bad_signature", Detail: err.Error()}
	}
	return n, nil
}

// firstDevice reports whether this is the first device of an account that has
// never had an active passkey: only that one is trusted without anybody
// vouching for it. An account whose only device signed out is not new.
func (t *txn) firstDevice(c *clientCtx) (bool, error) {
	var n int
	err := t.QueryRowContext(t.ctx, `SELECT (SELECT COUNT(*) FROM devices WHERE principal = ? AND status = 'verified' AND id != ?)
		+ (SELECT COUNT(*) FROM passkeys WHERE principal = ? AND activated_at IS NOT NULL)`, c.Principal, c.Device, c.Principal).Scan(&n)
	return n == 0, err
}

// activateDevice marks a device verified and its pending passkeys active.
func (t *txn) activateDevice(principal, device, by string) error {
	if _, err := t.ExecContext(t.ctx, `UPDATE devices SET status = 'verified', verified_at = ?, verified_by = ? WHERE id = ? AND principal = ?`, ts(t.now), by, device, principal); err != nil {
		return err
	}
	_, err := t.ExecContext(t.ctx, `UPDATE passkeys SET status = 'active', activated_at = ? WHERE device = ? AND status = 'pending'`, ts(t.now), device)
	return err
}

// SelfVerifyPayload is what a device signs with a passkey that is already
// active (synced from another device) to verify itself.
func SelfVerifyPayload(version, principal, device string) []byte {
	b, _ := model.DevicePayload(version, "hilp.device.self-verify", principal, device, "")
	return b
}

func (s *Server) clientSelfVerify(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	raw, p := readBody(w, r)
	if p != nil {
		writeProblem(w, p)
		return
	}
	var req struct {
		Proof webauthn.Assertion `json:"proof"`
	}
	if p := decodeJSON(raw, &req); p != nil {
		writeProblem(w, p)
		return
	}
	err := s.withTx(r.Context(), func(t *txn) error {
		pk, p := t.verifyPasskey(c.Principal, req.Proof, SelfVerifyPayload(c.Version, c.Principal, c.Device))
		if p != nil {
			return p
		}
		if err := t.activateDevice(c.Principal, c.Device, "passkey:"+pk.ID); err != nil {
			return err
		}
		return t.principalEvent(c.Principal, "devices", c.Device, map[string]any{"verified": c.Device})
	})
	if s.txError(w, err) {
		s.writeOwnDevice(w, r, c)
	}
}

func (s *Server) clientPasskeys(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	rows, err := s.db.QueryContext(r.Context(), `SELECT id, device, name, key_id, status, created_at, activated_at, revoked_at FROM passkeys WHERE principal = ? ORDER BY created_at`, c.Principal)
	if err != nil {
		s.internal(w, err)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, dev, name, kid, status, ca string
		var aa, ra sql.NullString
		rows.Scan(&id, &dev, &name, &kid, &status, &ca, &aa, &ra)
		out = append(out, map[string]any{"credential_id": id, "device": dev, "name": name, "key_id": kid, "status": status,
			"created": parseTS(ca), "activated": optTS(aa), "revoked": optTS(ra)})
	}
	writeJSON(w, 200, map[string]any{"passkeys": out})
}

func (s *Server) clientRevokePasskey(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	err := s.withTx(r.Context(), func(t *txn) error {
		res, err := t.ExecContext(t.ctx, `UPDATE passkeys SET status = 'revoked', revoked_at = ? WHERE id = ? AND principal = ? AND status != 'revoked'`, ts(t.now), r.PathValue("id"), c.Principal)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return &model.Problem{Status: 404, Code: "not_found", Detail: "no such passkey"}
		}
		return t.principalEvent(c.Principal, "devices", c.Device, map[string]any{"passkey_revoked": r.PathValue("id")})
	})
	if s.txError(w, err) {
		w.WriteHeader(204)
	}
}

func (s *Server) clientVAPID(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	writeJSON(w, 200, map[string]any{"public_key": s.vapid.PublicKey()})
}
