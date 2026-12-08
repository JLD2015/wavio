package crypto

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"testing"
	"time"
)

func TestES256(t *testing.T) {
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	j := PublicJWK(priv)
	pub, err := ParseJWK(j)
	if err != nil {
		t.Fatal(err)
	}
	sig := SignES256(priv, []byte("hello"))
	if !VerifyES256(pub, []byte("hello"), sig) || VerifyES256(pub, []byte("hellO"), sig) {
		t.Fatal("DER verify")
	}
	h := sha256.Sum256([]byte("raw"))
	r, s, _ := ecdsa.Sign(rand.Reader, priv, h[:])
	raw := make([]byte, 64)
	r.FillBytes(raw[:32])
	s.FillBytes(raw[32:])
	if !VerifyES256(pub, []byte("raw"), base64.RawURLEncoding.EncodeToString(raw)) {
		t.Fatal("raw verify")
	}
	if len(Thumbprint(j)) != 43 {
		t.Fatal("thumbprint")
	}
	bad := j
	bad.X = base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	if _, err := ParseJWK(bad); err == nil {
		t.Fatal("accepted off-curve point")
	}
}

func TestThumbprintRFC7638(t *testing.T) {
	// Not the RSA example of the RFC; checks the member order is fixed.
	a := Thumbprint(JWK{Kty: "EC", Crv: "P-256", X: "a", Y: "b"})
	sum := sha256.Sum256([]byte(`{"crv":"P-256","kty":"EC","x":"a","y":"b"}`))
	if a != base64.RawURLEncoding.EncodeToString(sum[:]) {
		t.Fatal(a)
	}
}

func TestPassword(t *testing.T) {
	h, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !CheckPassword(h, "correct horse") || CheckPassword(h, "wrong") {
		t.Fatal("password check")
	}
}

func TestTOTP(t *testing.T) {
	// RFC 6238 appendix B, SHA-1 secret "12345678901234567890".
	secret := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	c, _ := TOTP(secret, time.Unix(59, 0))
	if c != "287082" {
		t.Fatal(c)
	}
	if !CheckTOTP(secret, "287082", time.Unix(80, 0)) || CheckTOTP(secret, "287082", time.Unix(200, 0)) {
		t.Fatal("window")
	}
}

func TestPKCE(t *testing.T) {
	// RFC 7636 appendix B.
	if !CheckPKCE("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk", "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM") {
		t.Fatal("pkce")
	}
}
