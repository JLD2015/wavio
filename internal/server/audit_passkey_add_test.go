package server

import (
	"testing"

	"github.com/jld2015/wavio/internal/crypto"
	"github.com/jld2015/wavio/internal/model"
	"github.com/jld2015/wavio/internal/webauthn"
)

// W-14: from a verified device, the bearer token alone registered a passkey
// that was active at once and could sign A2 approvals. Now a new passkey from
// a verified device needs a proof by an existing passkey of the principal,
// over a hilp.passkey.add payload that names this device and the new key.
func TestAddPasskeyFromVerifiedDeviceNeedsProof(t *testing.T) {
	e := newEnv(t)
	rp := e.srv.rp()
	phone := e.signInPWA("iPhone")
	owner := webauthn.NewSoftAuthenticator(rp)
	phone.registerPasskey(owner) // first device: verified, passkey active

	options := func() string {
		var opts struct{ PublicKey struct{ Challenge string } }
		if c := e.do("POST", "/client/v1/webauthn/register/options", phone.token, map[string]any{}, &opts); c != 200 {
			t.Fatalf("options %d", c)
		}
		return opts.PublicKey.Challenge
	}
	countActive := func() int {
		var n int
		e.srv.db.QueryRow(`SELECT COUNT(*) FROM passkeys WHERE principal = ? AND status = 'active'`, principal).Scan(&n)
		return n
	}

	// The token alone: refused, and nothing is stored.
	attacker := webauthn.NewSoftAuthenticator(rp)
	var prob map[string]any
	if c := e.do("POST", "/client/v1/webauthn/register", phone.token, map[string]any{"credential": attacker.Create(options())}, &prob); c == 200 {
		t.Fatalf("a bearer token alone added a passkey: %v", prob)
	} else if prob["code"] != "proof_required" {
		t.Fatalf("want proof_required, got %d %v", c, prob)
	}
	if n := countActive(); n != 1 {
		t.Fatalf("%d active passkeys after a refused add", n)
	}

	// A proof by the new passkey itself (not an existing one): refused.
	kid := crypto.Thumbprint(crypto.PublicJWK(attacker.Key))
	pl, _ := model.DevicePayload(model.Version, "hilp.passkey.add", principal, phone.device, kid)
	if c := e.do("POST", "/client/v1/webauthn/register", phone.token, map[string]any{"credential": attacker.Create(options()), "proof": attacker.Get(webauthn.Challenge(pl))}, &prob); c == 200 {
		t.Fatal("the new passkey vouched for itself")
	}

	// A proof by the owner's passkey for a different key: refused.
	second := webauthn.NewSoftAuthenticator(rp)
	if c := e.do("POST", "/client/v1/webauthn/register", phone.token, map[string]any{"credential": second.Create(options()), "proof": owner.Get(webauthn.Challenge(pl))}, &prob); c == 200 {
		t.Fatal("a proof for another key was accepted")
	}

	// A proof by the owner's passkey over this key: active.
	kid2 := crypto.Thumbprint(crypto.PublicJWK(second.Key))
	pl2, _ := model.DevicePayload(model.Version, "hilp.passkey.add", principal, phone.device, kid2)
	var d deviceView
	if c := e.do("POST", "/client/v1/webauthn/register", phone.token, map[string]any{"credential": second.Create(options()), "proof": owner.Get(webauthn.Challenge(pl2))}, &d); c != 200 {
		t.Fatalf("a proven add was refused: %d %+v", c, d)
	}
	if n := countActive(); n != 2 {
		t.Fatalf("%d active passkeys after a proven add", n)
	}
}
