package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jld2015/wavio/internal/crypto"
	"github.com/jld2015/wavio/internal/model"
	"github.com/jld2015/wavio/internal/webauthn"
)

// The test vectors of the 2.0 specification (docs/spec/2.0/vectors/). They are
// made once, with -update, and every run checks them against this server's own
// code. tools/check-vectors.py checks them against the agents' helper.
var updateVectors = flag.Bool("update", false, "write new test vectors")

const vectorsDir = "../../docs/spec/2.0/vectors/"

type vectorKey struct {
	KeyID        string     `json:"key_id"`
	CredentialID string     `json:"credential_id"`
	JWK          crypto.JWK `json:"jwk"`
	Status       string     `json:"status"`
	Revoked      *string    `json:"revoked"`
}

type approvalCase struct {
	Name   string       `json:"name"`
	OK     bool         `json:"ok"`
	Signed string       `json:"signed"`
	Proof  *model.Proof `json:"proof"`
}

type approvalVectors struct {
	About  string `json:"about"`
	Now    string `json:"now"`
	Expect struct {
		RPID      string        `json:"rp_id"`
		Origin    string        `json:"origin"`
		KeyIDs    []string      `json:"key_ids"`
		Agent     string        `json:"agent"`
		Principal string        `json:"principal"`
		Action    *model.Action `json:"action"`
	} `json:"expect"`
	Keys  []vectorKey    `json:"keys"`
	Cases []approvalCase `json:"cases"`
}

type actionVectors struct {
	About string `json:"about"`
	Cases []struct {
		Name string          `json:"name"`
		A    json.RawMessage `json:"a"`
		B    json.RawMessage `json:"b"`
		Same bool            `json:"same"`
	} `json:"cases"`
}

func readVectors(t *testing.T, name string, into any) {
	t.Helper()
	b, err := os.ReadFile(vectorsDir + name)
	if err == nil {
		err = json.Unmarshal(b, into)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestVectorsActions(t *testing.T) {
	var v actionVectors
	readVectors(t, "actions.json", &v)
	for _, c := range v.Cases {
		if got := model.SameAction(&model.Action{Type: "x", Params: c.A}, &model.Action{Type: "x", Params: c.B}); got != c.Same {
			t.Errorf("%s: same is %v", c.Name, got)
		}
	}
}

func TestVectorsApprovals(t *testing.T) {
	if *updateVectors {
		writeApprovalVectors(t)
	}
	var v approvalVectors
	readVectors(t, "approvals.json", &v)
	for _, c := range v.Cases {
		if err := checkVector(&v, c); (err == nil) != c.OK {
			t.Errorf("%s: want ok %v, got %v", c.Name, c.OK, err)
		}
	}
}

// checkVector is section 7 of the Client API, and the four steps for whoever
// moves the money.
func checkVector(v *approvalVectors, c approvalCase) error {
	signed, err := base64.RawURLEncoding.DecodeString(c.Signed)
	if err != nil {
		return err
	}
	var key *vectorKey
	for i := range v.Keys {
		if v.Keys[i].CredentialID == c.Proof.CredentialID {
			key = &v.Keys[i]
		}
	}
	if key == nil || key.Revoked != nil || !model.In(crypto.Thumbprint(key.JWK), v.Expect.KeyIDs) {
		return fmt.Errorf("the key is not one to trust")
	}
	pub, err := crypto.ParseJWK(key.JWK)
	if err != nil {
		return err
	}
	rp := webauthn.RP{ID: v.Expect.RPID, Origin: v.Expect.Origin}
	if _, err := rp.VerifyAssertion(assertion(c.Proof), pub, webauthn.Challenge(signed), 0); err != nil {
		return err
	}
	a, err := model.ParseApproval(signed)
	if err != nil {
		return err
	}
	now, _ := time.Parse(time.RFC3339, v.Now)
	switch {
	case a.Outcome != "approved" || a.Mode != "live":
		return fmt.Errorf("not a live approval")
	case a.Agent != v.Expect.Agent || a.Principal != v.Expect.Principal:
		return fmt.Errorf("another agent or person")
	case !a.Expires.After(now):
		return fmt.Errorf("expired")
	case !model.SameAction(a.Action, v.Expect.Action):
		return fmt.Errorf("another action")
	}
	return nil
}

func writeApprovalVectors(t *testing.T) {
	v := approvalVectors{Now: "2026-12-08T10:07:00Z",
		About: "Signed approvals, to check as section 7 of the Client API and 'For whoever moves the money' of the Agent API say, at the time `now` and against `expect`. The keys were made for this file."}
	rp := webauthn.RP{ID: "inbox.fernhill.example", Origin: "https://inbox.fernhill.example"}
	e := &v.Expect
	e.RPID, e.Origin, e.Agent, e.Principal = rp.ID, rp.Origin, "otto.finance@fernhill.example", "sam@fernhill.example"
	const params = `{"to":"Northgrid Energy","amount":"18420.55 USD","reference":"INV-2026-11-0931","urgent":false,"copies":1}`
	e.Action = &model.Action{Type: "bank.payment", Params: json.RawMessage(params)}
	good, revoked, stranger := webauthn.NewSoftAuthenticator(rp), webauthn.NewSoftAuthenticator(rp), webauthn.NewSoftAuthenticator(rp)
	when := "2026-12-08T09:00:00Z"
	for _, k := range []*webauthn.SoftAuthenticator{good, revoked, stranger} {
		j := crypto.PublicJWK(k.Key)
		vk := vectorKey{KeyID: crypto.Thumbprint(j), CredentialID: k.ID(), JWK: j, Status: "active"}
		if k == revoked {
			vk.Status, vk.Revoked = "revoked", &when
		}
		if k != stranger {
			e.KeyIDs = append(e.KeyIDs, vk.KeyID)
		}
		v.Keys = append(v.Keys, vk)
	}
	const base = `{"format":"hilp-approval-1","ask":"01JF3Q8Z5W7G2K4M9P6R1T3V5X","revision":1,"agent":"otto.finance@fernhill.example","principal":"sam@fernhill.example","mode":"live","expires":"2026-12-09T17:00:00Z","shown":{"title":"Pay Northgrid Energy $18,420.55 for November?","detail":null,"facts":[{"text":"The invoice matches the meter readings","source":"Invoice INV-2026-11-0931","at":"2026-12-08T03:41:00Z"}],"recommendation":{"outcome":"approved","reason":"Complete, and due on the 15th"},"follow_up":null},"action":{"type":"bank.payment","params":` + params + `},"response":"01JF3TB7M2C8D4F6H9J1K3N5P7","outcome":"approved","at":"2026-12-08T10:06:12Z"}`
	swap := func(old, new string) string {
		if strings.Count(base, old) != 1 {
			t.Fatalf("%q is in the base %d times", old, strings.Count(base, old))
		}
		return strings.Replace(base, old, new, 1)
	}
	sign := func(k *webauthn.SoftAuthenticator, text string) *model.Proof {
		as := k.Get(webauthn.Challenge([]byte(text)))
		return &model.Proof{Type: "webauthn", CredentialID: as.CredentialID, ClientDataJSON: as.ClientDataJSON, AuthenticatorData: as.AuthenticatorData, Signature: as.Signature}
	}
	add := func(name string, ok bool, text string, p *model.Proof) {
		v.Cases = append(v.Cases, approvalCase{Name: name, OK: ok, Signed: base64.RawURLEncoding.EncodeToString([]byte(text)), Proof: p})
	}
	both := func(name string, ok bool, text string) { add(name, ok, text, sign(good, text)) }

	both("an approval", true, base)
	var pretty bytes.Buffer
	json.Indent(&pretty, []byte(base), "", "  ")
	both("the same with other white space: the bytes as signed count", true, pretty.String())
	both("the params in another order, and 1.0 for 1", true, swap(params, `{"copies":1.0,"urgent":false,"reference":"INV-2026-11-0931","amount":"18420.55 USD","to":"Northgrid Energy"}`))
	both("with a follow-up", true, swap(`"follow_up":null`, `"follow_up":{"detail":"The meter reading is attached to the invoice","facts":null}`))

	add("bytes changed after signing", false, swap(`18420.55 USD`, `18420.56 USD`), sign(good, base))
	add("another challenge: an old signature under new bytes", false, base, sign(good, swap(`"revision":1`, `"revision":2`)))
	p := sign(good, base)
	sig, _ := base64.RawURLEncoding.DecodeString(p.Signature)
	sig[len(sig)-1] ^= 1
	p.Signature = base64.RawURLEncoding.EncodeToString(sig)
	add("a wrong signature", false, base, p)
	add("a passkey that was revoked", false, base, sign(revoked, base))
	add("a passkey the server lists but nobody pinned", false, base, sign(stranger, base))
	elsewhere := *good
	elsewhere.RP = webauthn.RP{ID: rp.ID, Origin: "https://fernhill.example"}
	add("signed on another origin", false, base, sign(&elsewhere, base))
	elsewhere.RP = webauthn.RP{ID: "fernhill.example", Origin: rp.Origin}
	add("signed for another rp_id", false, base, sign(&elsewhere, base))
	add("the person was present but not verified", false, base, handSigned(good, base, "webauthn.get", 0x01))
	add("a registration, not a signature", false, base, handSigned(good, base, "webauthn.create", 0x05))

	both("a member twice: outcome", false, swap(`"outcome":"approved","at"`, `"outcome":"declined","outcome":"approved","at"`))
	both("a member twice, deep in the params", false, swap(`"amount":"18420.55 USD"`, `"amount":"1.00 USD","amount":"18420.55 USD"`))
	both("detail left out instead of null", false, swap(`"detail":null,`, ``))
	both("an unknown member", false, swap(`"mode":"live"`, `"mode":"live","note":"only if it is due"`))
	both("an unknown member in shown", false, swap(`"detail":null`, `"detail":null,"hint":"x"`))
	both("an unknown member in shown.follow_up", false, swap(`"follow_up":null`, `"follow_up":{"detail":null,"facts":null,"title":"x"}`))
	both("another format", false, swap(`hilp-approval-1`, `hilp-approval-2`))
	both("a decline", false, swap(`"response":"01JF3TB7M2C8D4F6H9J1K3N5P7","outcome":"approved"`, `"response":"01JF3TB7M2C8D4F6H9J1K3N5P7","outcome":"declined"`))
	both("a test answer", false, swap(`"mode":"live"`, `"mode":"test"`))
	both("another agent's approval", false, swap(`otto.finance@`, `otto.server@`))
	both("another person's approval", false, swap(`sam@`, `alex@`))
	both("expired", false, swap(`2026-12-09T17:00:00Z`, `2026-12-08T10:06:59Z`))
	both("another amount", false, swap(`18420.55 USD`, `18420.5 USD`))
	both("a number where a string is meant", false, swap(`"copies":1`, `"copies":"1"`))
	both("another type of action", false, swap(`"type":"bank.payment"`, `"type":"bank.refund"`))

	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(vectorsDir+"approvals.json", b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// handSigned is a correct signature over client and authenticator data that a
// real passkey would not have made for an approval.
func handSigned(k *webauthn.SoftAuthenticator, text, typ string, flags byte) *model.Proof {
	b64 := base64.RawURLEncoding
	as := k.Get(webauthn.Challenge([]byte(text)))
	ad, _ := b64.DecodeString(as.AuthenticatorData)
	ad[32] = flags
	cd, _ := json.Marshal(map[string]any{"type": typ, "challenge": webauthn.Challenge([]byte(text)), "origin": k.RP.Origin, "crossOrigin": false})
	h := sha256.Sum256(cd)
	msg := append(append([]byte{}, ad...), h[:]...)
	return &model.Proof{Type: "webauthn", CredentialID: k.ID(), ClientDataJSON: b64.EncodeToString(cd), AuthenticatorData: b64.EncodeToString(ad), Signature: crypto.SignES256(k.Key, msg)}
}
