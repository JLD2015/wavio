package webauthn

import (
	"testing"

	"github.com/jld2015/wavio/internal/crypto"
)

func TestRoundTrip(t *testing.T) {
	rp := RP{ID: "hilp.example.com", Origin: "https://hilp.example.com"}
	a := NewSoftAuthenticator(rp)
	cred, err := rp.VerifyRegistration(a.Create("chal-1"), "chal-1")
	if err != nil {
		t.Fatal(err)
	}
	if cred.ID != a.ID() || cred.JWK != crypto.PublicJWK(a.Key) {
		t.Fatal("credential")
	}
	if _, err := rp.VerifyRegistration(a.Create("chal-1"), "other"); err == nil {
		t.Fatal("wrong challenge accepted")
	}
	pub, _ := crypto.ParseJWK(cred.JWK)
	ch := Challenge([]byte(`{"x":1}`))
	n, err := rp.VerifyAssertion(a.Get(ch), pub, ch, 0)
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if _, err := rp.VerifyAssertion(a.Get(ch), pub, Challenge([]byte(`{"x":2}`)), n); err == nil {
		t.Fatal("assertion over another payload accepted")
	}
	evil := RP{ID: "evil.example", Origin: "https://evil.example"}
	b := NewSoftAuthenticator(evil)
	b.Key = a.Key
	if _, err := rp.VerifyAssertion(b.Get(ch), pub, ch, 0); err == nil {
		t.Fatal("other origin accepted")
	}
	as := a.Get(ch)
	a.Count = 0
	if _, err := rp.VerifyAssertion(as, pub, ch, 5); err == nil {
		t.Fatal("counter regression accepted")
	}
}
