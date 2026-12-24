package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jld2015/wavio/internal/model"
	"github.com/jld2015/wavio/internal/webauthn"
)

func (e *env) signInOptions() string {
	e.t.Helper()
	var opts struct {
		PublicKey struct {
			Challenge        string `json:"challenge"`
			RPID             string `json:"rpId"`
			UserVerification string `json:"userVerification"`
			AllowCredentials []any  `json:"allowCredentials"`
		} `json:"publicKey"`
	}
	if code := e.do("POST", "/oauth/passkey/options", "", nil, &opts); code != 200 {
		e.t.Fatalf("options %d", code)
	}
	if o := opts.PublicKey; o.RPID != e.srv.rp().ID || o.UserVerification != "required" || len(o.AllowCredentials) != 0 {
		e.t.Fatalf("options %+v", o)
	}
	return opts.PublicKey.Challenge
}

func (e *env) passkeyGrant(as webauthn.Assertion, clientID, deviceID string) (int, map[string]any) {
	e.t.Helper()
	b, _ := json.Marshal(as)
	resp, err := http.PostForm(e.ts.URL+"/oauth/token", url.Values{"grant_type": {grantPasskey}, "client_id": {clientID}, "assertion": {string(b)}, "device_id": {deviceID}})
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestPasskeySignIn(t *testing.T) {
	e := newEnv(t)
	pwa := e.srv.pwaClientID()
	phone := e.signInPWA("iPhone")
	key := webauthn.NewSoftAuthenticator(e.srv.rp())
	phone.registerPasskey(key)

	status := func(token string) string {
		var me struct {
			Device struct{ Status string } `json:"device"`
		}
		if code := e.do("GET", "/client/v1/me", token, nil, &me); code != 200 {
			return http.StatusText(code)
		}
		return me.Device.Status
	}

	// A new installation: the passkey alone signs in, on a verified device.
	as := key.Get(e.signInOptions())
	code, tok := e.passkeyGrant(as, pwa, "")
	if code != 200 || tok["principal"] != principal || tok["device_id"] == phone.device || status(tok["access_token"].(string)) != "verified" {
		t.Fatalf("passkey sign-in %d %v", code, tok)
	}
	// The same assertion doesn't work twice, whatever the padding, and even
	// from an authenticator without a counter.
	if code, out := e.passkeyGrant(as, pwa, ""); code != 400 || out["error"] != "invalid_grant" {
		t.Fatalf("replay %d %v", code, out)
	}
	e.srv.db.Exec(`UPDATE passkeys SET sign_count = 0`)
	if code, _ := e.passkeyGrant(as, pwa, ""); code != 400 {
		t.Fatalf("replay without a counter: %d", code)
	}

	// An installation whose session ended stays the same device.
	code, tok = e.passkeyGrant(key.Get(e.signInOptions()), pwa, phone.device)
	if code != 200 || tok["device_id"] != phone.device {
		t.Fatalf("same device: %d %v", code, tok)
	}
	if status(phone.token) == "verified" {
		t.Fatal("the device's earlier token still works")
	}
	phone.token = tok["access_token"].(string)

	// Refused: an unknown passkey, another app, another challenge, an old one.
	stranger := webauthn.NewSoftAuthenticator(e.srv.rp())
	for name, try := range map[string]func() (int, map[string]any){
		"unknown passkey": func() (int, map[string]any) { return e.passkeyGrant(stranger.Get(e.signInOptions()), pwa, "") },
		"forged passkey": func() (int, map[string]any) {
			f := stranger.Get(e.signInOptions())
			f.CredentialID = key.ID()
			return e.passkeyGrant(f, pwa, "")
		},
		"another app": func() (int, map[string]any) {
			return e.passkeyGrant(key.Get(e.signInOptions()), "https://other.example/app.json", "")
		},
		"self-made challenge": func() (int, map[string]any) {
			return e.passkeyGrant(key.Get(webauthn.Challenge(SelfVerifyPayload(model.Version, principal, phone.device))), pwa, "")
		},
		"registration challenge": func() (int, map[string]any) {
			return e.passkeyGrant(key.Get(e.srv.regChallenge(&clientCtx{}, e.clk.Now())), pwa, "")
		},
		"old challenge": func() (int, map[string]any) {
			return e.passkeyGrant(key.Get(e.srv.signInChallenge(e.clk.Now().Add(-6*time.Minute))), pwa, "")
		},
	} {
		if code, out := try(); code != 400 || out["access_token"] != nil {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}

	// A pending passkey, never approved, can't sign in.
	tablet := e.signInPWA("iPad")
	pending := webauthn.NewSoftAuthenticator(e.srv.rp())
	if d := tablet.registerPasskey(pending); d.Status != "pending" {
		t.Fatalf("tablet %+v", d)
	}
	if code, _ := e.passkeyGrant(pending.Get(e.signInOptions()), pwa, tablet.device); code != 400 {
		t.Fatalf("pending passkey signed in: %d", code)
	}
}

func TestSignOutKeepsThePasskey(t *testing.T) {
	e := newEnv(t)
	pwa := e.srv.pwaClientID()
	phone := e.signInPWA("iPhone")
	key := webauthn.NewSoftAuthenticator(e.srv.rp())
	phone.registerPasskey(key)
	if code := e.do("DELETE", "/client/v1/devices/"+phone.device+"?keep_passkeys=true", phone.token, nil, nil); code != 204 {
		t.Fatalf("sign out %d", code)
	}
	code, tok := e.passkeyGrant(key.Get(e.signInOptions()), pwa, phone.device)
	if code != 200 || tok["device_id"] == phone.device {
		t.Fatalf("back in: %d %v (a revoked device must not come back)", code, tok)
	}
	// The passkey now belongs to the new device: removing that one from
	// another device revokes it, with or without keep_passkeys.
	_, mac := e.passkeyGrant(key.Get(e.signInOptions()), pwa, "")
	if code := e.do("DELETE", "/client/v1/devices/"+tok["device_id"].(string)+"?keep_passkeys=true", mac["access_token"].(string), nil, nil); code != 204 {
		t.Fatalf("remove %d", code)
	}
	if code, _ := e.passkeyGrant(key.Get(e.signInOptions()), pwa, ""); code != 400 {
		t.Fatalf("a removed device's passkey signed in: %d", code)
	}
}

func TestSignInPageAsksForNoName(t *testing.T) {
	e := newEnv(t)
	q := url.Values{"response_type": {"code"}, "client_id": {e.srv.pwaClientID()}, "redirect_uri": {e.ts.URL + "/app/callback"},
		"code_challenge": {strings.Repeat("A", 43)}, "code_challenge_method": {"S256"}, "state": {"s"}}
	resp, err := http.Get(e.ts.URL + "/oauth/authorize?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if strings.Contains(string(b), "device_name") || !strings.Contains(string(b), `name="password"`) {
		t.Fatal("the sign-in page asks for a device name, or not for a password")
	}
}
