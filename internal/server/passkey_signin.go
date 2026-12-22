package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jld2015/wavio/internal/crypto"
	"github.com/jld2015/wavio/internal/ids"
	"github.com/jld2015/wavio/internal/webauthn"
)

// Signing in with a passkey alone, in the server's own web app: the passkey
// says who the person is (it is discoverable) and that they are there (user
// verification), so no address, password or code is asked for.

const (
	grantPasskey     = "urn:hilp:params:oauth:grant-type:passkey"
	signInTTL        = 5 * time.Minute
	signInMACContext = "webauthn.signin\x00"
)

// signInChallenge is stateless, like regChallenge: 16 random bytes, the
// time, and a MAC. Nobody is known yet, so it binds no principal; a used one
// is remembered until it expires (tokenFromPasskey).
func (s *Server) signInChallenge(now time.Time) string {
	b := make([]byte, 24, 40)
	rand.Read(b[:16])
	binary.BigEndian.PutUint64(b[16:24], uint64(now.Unix()))
	return base64.RawURLEncoding.EncodeToString(append(b, s.signInMAC(b)...))
}

func (s *Server) signInMAC(b []byte) []byte {
	mac, _ := base64.RawURLEncoding.DecodeString(crypto.MAC(s.formKey, signInMACContext+string(b)))
	return mac[:16]
}

func (s *Server) checkSignInChallenge(ch string, now time.Time) bool {
	b, err := webauthn.Decode(ch)
	if err != nil || len(b) != 40 {
		return false
	}
	age := now.Sub(time.Unix(int64(binary.BigEndian.Uint64(b[16:24])), 0))
	return subtle.ConstantTimeCompare(s.signInMAC(b[:24]), b[24:]) == 1 && age < signInTTL && age > -time.Minute
}

// handlePasskeyOptions returns PublicKeyCredentialRequestOptionsJSON for
// navigator.credentials.get(). It names no credential: the browser offers
// the passkeys it holds for this server, and the answer gives nothing away
// about who has an account.
func (s *Server) handlePasskeyOptions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"publicKey": map[string]any{
		"challenge":        s.signInChallenge(s.now()),
		"rpId":             s.rp().ID,
		"allowCredentials": []any{},
		"userVerification": "required",
		"timeout":          120000,
	}})
}

// tokenFromPasskey exchanges a passkey assertion over a sign-in challenge
// for tokens. The passkey is one the server already trusts to sign
// approvals, so the device it signs in is verified at once.
func (s *Server) tokenFromPasskey(w http.ResponseWriter, r *http.Request, f url.Values) {
	// Passkeys are bound to this origin, so only its own app can use them.
	if f.Get("client_id") != s.pwaClientID() {
		tokenError(w, 400, "unauthorized_client", "only this server's own app signs in with a passkey")
		return
	}
	var as webauthn.Assertion
	var cd struct {
		Challenge string `json:"challenge"`
	}
	json.Unmarshal([]byte(f.Get("assertion")), &as)
	raw, _ := webauthn.Decode(as.ClientDataJSON)
	json.Unmarshal(raw, &cd)
	challenge := strings.TrimRight(cd.Challenge, "=")
	if !s.checkSignInChallenge(challenge, s.now()) {
		tokenError(w, 400, "invalid_grant", "This sign-in took too long. Try again.")
		return
	}
	var out map[string]any
	err := s.withTx(r.Context(), func(t *txn) error {
		pk, err := loadPasskey(t.ctx, t, as.CredentialID)
		if err != nil || pk.Status != "active" {
			return errInvalidGrant
		}
		if _, p := t.verifyPasskeyChallenge(pk, as, challenge); p != nil {
			return errInvalidGrant
		}
		clientID, name := s.pwaClientID(), s.pwaMetadata().ClientName
		// One assertion signs in once. The key is the decoded challenge: base64
		// has more than one spelling of the same bytes.
		b, _ := webauthn.Decode(challenge)
		t.ExecContext(t.ctx, `DELETE FROM auth_codes WHERE expires < ?`, ts(t.now))
		if _, err := t.ExecContext(t.ctx, `INSERT INTO auth_codes (hash, principal, client_id, client_name, redirect_uri, challenge, device_name, expires, used) VALUES (?,?,?,?,'','','',?,1)`,
			ids.Hash("signin\x00"+string(b)), pk.Principal, clientID, name, ts(t.now.Add(signInTTL+time.Minute))); err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return errInvalidGrant
			}
			return err
		}
		// An app whose session ended says which device it was, and stays that
		// device: otherwise each sign-in would leave a dead twin in the list.
		dev := f.Get("device_id")
		var n int
		t.QueryRowContext(t.ctx, `SELECT COUNT(*) FROM devices WHERE id = ? AND principal = ? AND client_id = ? AND status != 'revoked'`, dev, pk.Principal, clientID).Scan(&n)
		if n == 1 {
			if _, err := t.ExecContext(t.ctx, `DELETE FROM tokens WHERE device = ?`, dev); err != nil {
				return err
			}
		} else if dev, err = t.addDevice(pk.Principal, deviceGuess(r.UserAgent(), name), clientID, name); err != nil {
			return err
		}
		if _, err := t.ExecContext(t.ctx, `UPDATE devices SET status = 'verified', verified_at = ?, verified_by = ? WHERE id = ? AND status != 'verified'`, ts(t.now), "passkey:"+pk.ID, dev); err != nil {
			return err
		}
		// A passkey whose device signed out belongs to the one it is used on
		// now, so removing that device still revokes it.
		if _, err := t.ExecContext(t.ctx, `UPDATE passkeys SET device = ? WHERE id = ? AND device IN (SELECT id FROM devices WHERE status = 'revoked')`, dev, pk.ID); err != nil {
			return err
		}
		if err := t.principalEvent(pk.Principal, "devices", "server", map[string]any{"verified": dev}); err != nil {
			return err
		}
		out, err = t.issueTokens(pk.Principal, dev, clientID)
		return err
	})
	if errors.Is(err, errInvalidGrant) {
		tokenError(w, 400, "invalid_grant", "That passkey isn’t active on this server. Use your password instead.")
		return
	}
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, 200, out)
}
