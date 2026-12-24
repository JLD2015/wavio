package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jld2015/wavio/internal/crypto"
	"github.com/jld2015/wavio/internal/ids"
	"github.com/jld2015/wavio/internal/model"
	"github.com/jld2015/wavio/internal/webauthn"
)

func (a *app) registerPasskey(auth *webauthn.SoftAuthenticator) deviceView {
	a.e.t.Helper()
	var opts struct {
		PublicKey struct {
			Challenge              string              `json:"challenge"`
			RP                     struct{ ID string } `json:"rp"`
			AuthenticatorSelection struct {
				UserVerification string `json:"userVerification"`
			} `json:"authenticatorSelection"`
		} `json:"publicKey"`
	}
	if code := a.e.do("POST", "/client/v1/webauthn/register/options", a.token, map[string]any{}, &opts); code != 200 {
		a.e.t.Fatalf("options %d", code)
	}
	if opts.PublicKey.RP.ID != auth.RP.ID || opts.PublicKey.AuthenticatorSelection.UserVerification != "required" {
		a.e.t.Fatalf("options %+v", opts)
	}
	var d deviceView
	if code := a.e.do("POST", "/client/v1/webauthn/register", a.token, map[string]any{"credential": auth.Create(opts.PublicKey.Challenge)}, &d); code != 200 {
		a.e.t.Fatalf("register %d %+v", code, d)
	}
	return d
}

func TestPWAPasskeysAndWebPush(t *testing.T) {
	e := newEnv(t)
	tok := e.agent("otto.accounting@fernhill.example", "Otto (accounting)")
	rp := e.srv.rp()

	// The server serves its own PWA's client metadata; sign-in needs no fetch.
	var md ClientMetadata
	e.do("GET", "/app/client.json", "", nil, &md)
	if md.ClientID != e.ts.URL+"/app/client.json" || md.RedirectURIs[0] != e.ts.URL+"/app/callback" {
		t.Fatalf("metadata %+v", md)
	}
	var disc map[string]map[string]any
	e.do("GET", "/.well-known/hilp", "", nil, &disc)
	vapid := disc["hilp"]["web_push"].(map[string]any)["vapid_public_key"].(string)

	phone := e.signInPWA("iPhone")
	passkey := webauthn.NewSoftAuthenticator(rp)
	if d := phone.registerPasskey(passkey); d.Status != "verified" || d.Passkey == nil || d.Passkey.Status != "active" {
		t.Fatalf("first device: %+v", d)
	}

	// Web Push: the pusher is the browser's subscription.
	got := make(chan *http.Request, 10)
	pushSvc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- r
		w.WriteHeader(201)
	}))
	defer pushSvc.Close()
	var v struct {
		PublicKey string `json:"public_key"`
	}
	e.do("GET", "/client/v1/push/vapid", phone.token, nil, &v)
	if v.PublicKey != vapid {
		t.Fatal("vapid key differs between discovery and the client API")
	}
	sub := map[string]any{"kind": "webpush", "url": pushSvc.URL + "/wpush/v2/abc",
		"keys": map[string]string{"p256dh": "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4", "auth": "BTBZMqHH6r4Tts7J_aSIgg"}}
	if code := e.do("PUT", "/client/v1/pushers", phone.token, sub, nil); code != 200 {
		t.Fatalf("webpush pusher %d", code)
	}

	ask := model.Ask{HILP: model.Version, ID: ids.NewULID(), Agent: "otto.accounting@fernhill.example", Principal: principal, Kind: "approval", Mode: "live",
		Title: "Pay Northgrid Energy R 4 210.55 from Main account 1234?", Recommendation: &model.Recommendation{Option: "approve", Reason: "Invoice complete and due Friday"},
		Answer:  &model.AnswerSpec{Type: "confirm"},
		Action:  &model.Action{Type: "bank.payment", Params: json.RawMessage(`{"from":"Main account ...1234","to":"Northgrid Energy","amount":"4210.55 ZAR"}`)},
		Expires: e.clk.Now().Add(10 * time.Hour)}
	ask.Recommendation = &model.Recommendation{Value: json.RawMessage(`{"confirm":true}`), Reason: "Invoice complete and due Friday"}
	ask.Action.Digest, _ = model.ActionDigest("live", ask.Action)
	if code := e.do("PUT", "/agent/v1/asks/"+ask.ID, tok, ask, nil); code != 201 {
		t.Fatalf("create %d", code)
	}
	e.srv.WaitPushes()
	select {
	case r := <-got:
		if !strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") || !strings.HasSuffix(r.Header.Get("Authorization"), "k="+vapid) ||
			r.Header.Get("Content-Encoding") != "aes128gcm" || r.Header.Get("TTL") == "" {
			t.Fatalf("web push headers %v", r.Header)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no web push")
	}

	// Approve with the passkey: the challenge is the hash of the payload.
	r := model.Response{ID: ids.NewULID(), Ask: ask.ID, Outcome: "answered", Value: json.RawMessage(`{"confirm":true}`), At: e.clk.Now().UTC().Truncate(time.Second)}
	payload, _ := model.SigningPayload(principal, &ask, &r)
	other, _ := model.SigningPayload(principal, &ask, &model.Response{ID: r.ID, Outcome: "answered", Value: json.RawMessage(`{"confirm":false}`), At: r.At})
	bad := passkey.Get(webauthn.Challenge(other))
	r.Proof = &model.Proof{Type: "webauthn", CredentialID: bad.CredentialID, ClientDataJSON: bad.ClientDataJSON, AuthenticatorData: bad.AuthenticatorData, Signature: bad.Signature}
	if code := e.do("PUT", "/client/v1/asks/"+ask.ID+"/responses/"+r.ID, phone.token, r, nil); code != 422 {
		t.Fatalf("assertion over another answer accepted: %d", code)
	}
	as := passkey.Get(webauthn.Challenge(payload))
	r.Proof = &model.Proof{Type: "webauthn", CredentialID: as.CredentialID, ClientDataJSON: as.ClientDataJSON, AuthenticatorData: as.AuthenticatorData, Signature: as.Signature}
	var out AskView
	if code := e.do("PUT", "/client/v1/asks/"+ask.ID+"/responses/"+r.ID, phone.token, r, &out); code != 201 || out.Responses[0].Assurance != "A2" {
		t.Fatalf("passkey approval %d %+v", code, out)
	}
	e.srv.WaitPushes()
	select {
	case r := <-got:
		t.Fatalf("a silent sync push went to Web Push: %v", r.URL)
	default:
	}

	// The agent verifies the approval itself from the published passkey.
	var keys struct {
		Keys []struct {
			Type, KeyID, CredentialID, RPID, Origin string
			JWK                                     crypto.JWK
		}
	}
	var rawKeys map[string]json.RawMessage
	e.do("GET", "/agent/v1/principals/"+principal+"/keys", tok, nil, &rawKeys)
	var list []map[string]any
	json.Unmarshal(rawKeys["keys"], &list)
	_ = keys
	var full AskView
	e.do("GET", "/agent/v1/asks/"+ask.ID, tok, nil, &full)
	resp := full.Responses[0]
	found := false
	for _, k := range list {
		if k["type"] == "webauthn" && k["credential_id"] == resp.Proof.CredentialID && k["status"] == "verified" {
			jb, _ := json.Marshal(k["jwk"])
			var j crypto.JWK
			json.Unmarshal(jb, &j)
			pub, _ := crypto.ParseJWK(j)
			pl, _ := model.SigningPayload(principal, &full.Ask, &resp)
			agentRP := webauthn.RP{ID: k["rp_id"].(string), Origin: k["origin"].(string)}
			if _, err := agentRP.VerifyAssertion(webauthn.Assertion{CredentialID: resp.Proof.CredentialID, ClientDataJSON: resp.Proof.ClientDataJSON,
				AuthenticatorData: resp.Proof.AuthenticatorData, Signature: resp.Proof.Signature}, pub, webauthn.Challenge(pl), 0); err != nil {
				t.Fatalf("agent verification: %v", err)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("passkey not published: %+v", list)
	}

	// A laptop with the same synced passkey verifies itself.
	laptop := e.signInPWA("MacBook")
	if code := e.do("GET", "/client/v1/sync", laptop.token, nil, nil); code != 403 {
		t.Fatalf("new device synced before verification: %d", code)
	}
	selfAs := passkey.Get(webauthn.Challenge(SelfVerifyPayload(model.Version, principal, laptop.device)))
	var d deviceView
	if code := e.do("POST", "/client/v1/device/verify-self", laptop.token, map[string]any{"proof": selfAs}, &d); code != 200 || d.Status != "verified" {
		t.Fatalf("self-verify %d %+v", code, d)
	}
	// An assertion for one device can't verify another.
	tablet := e.signInPWA("iPad")
	if code := e.do("POST", "/client/v1/device/verify-self", tablet.token, map[string]any{"proof": selfAs}, nil); code != 422 {
		t.Fatalf("replayed self-verify accepted: %d", code)
	}

	// The tablet makes its own new passkey: pending until the phone approves.
	tabletKey := webauthn.NewSoftAuthenticator(rp)
	td := tablet.registerPasskey(tabletKey)
	if td.Status != "pending" || td.Passkey.Status != "pending" {
		t.Fatalf("second passkey: %+v", td)
	}
	vp, _ := model.DevicePayload(model.Version, "hilp.device.verify", principal, tablet.device, td.Passkey.KeyID)
	if code := e.do("POST", "/client/v1/devices/"+tablet.device+"/verify", phone.token, map[string]any{"proof": passkey.Get(webauthn.Challenge(vp))}, nil); code != 204 {
		t.Fatalf("verify tablet %d", code)
	}
	var pks struct{ Passkeys []map[string]any }
	e.do("GET", "/client/v1/passkeys", tablet.token, nil, &pks)
	if len(pks.Passkeys) != 2 || pks.Passkeys[1]["status"] != "active" {
		t.Fatalf("passkeys %+v", pks)
	}
}
