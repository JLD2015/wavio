// Package webauthn verifies passkey registrations and assertions (W3C Web
// Authentication Level 3) for ES256 credentials, with only the standard
// library. HILP uses passkeys for A2 approvals from its PWA: the challenge
// of an assertion is the SHA-256 of the canonical payload being approved.
package webauthn

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jld2015/wavio/internal/crypto"
)

var b64 = base64.RawURLEncoding

// Decode reads base64url with or without padding.
func Decode(s string) ([]byte, error) { return b64.DecodeString(strings.TrimRight(s, "=")) }

// Relying party: the server's host and origin.
type RP struct {
	ID     string // "inbox.fernhill.example"
	Origin string // "https://inbox.fernhill.example"
}

const (
	flagUP = 0x01
	flagUV = 0x04
	flagAT = 0x40
)

type clientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin"`
}

func (rp RP) checkClientData(raw []byte, typ, challenge string) error {
	var cd clientData
	if err := json.Unmarshal(raw, &cd); err != nil {
		return errors.New("clientDataJSON is not JSON")
	}
	if cd.Type != typ {
		return fmt.Errorf("clientDataJSON.type must be %s", typ)
	}
	if strings.TrimRight(cd.Challenge, "=") != strings.TrimRight(challenge, "=") {
		return errors.New("the challenge does not match")
	}
	if cd.Origin != rp.Origin || cd.CrossOrigin {
		return fmt.Errorf("origin %q is not %s", cd.Origin, rp.Origin)
	}
	return nil
}

type authData struct {
	rpIDHash  []byte
	flags     byte
	signCount uint32
	credID    []byte
	coseKey   []byte
}

func parseAuthData(b []byte, wantCred bool) (*authData, error) {
	if len(b) < 37 {
		return nil, errors.New("authenticatorData is too short")
	}
	a := &authData{rpIDHash: b[:32], flags: b[32], signCount: binary.BigEndian.Uint32(b[33:37])}
	if !wantCred {
		return a, nil
	}
	if a.flags&flagAT == 0 || len(b) < 55 {
		return nil, errors.New("no attested credential data")
	}
	n := int(binary.BigEndian.Uint16(b[53:55]))
	if len(b) < 55+n {
		return nil, errors.New("credential id truncated")
	}
	a.credID = b[55 : 55+n]
	rest := b[55+n:]
	// The COSE key is the first CBOR item after the credential id.
	_, used, err := decodeCBOR(rest)
	if err != nil {
		return nil, fmt.Errorf("credential public key: %w", err)
	}
	a.coseKey = rest[:used]
	return a, nil
}

func (rp RP) checkAuthData(a *authData) error {
	h := sha256.Sum256([]byte(rp.ID))
	if !bytes.Equal(a.rpIDHash, h[:]) {
		return errors.New("rpIdHash is not this server's")
	}
	if a.flags&flagUP == 0 || a.flags&flagUV == 0 {
		return errors.New("the user must be present and verified (biometrics or device PIN)")
	}
	return nil
}

// coseToJWK reads an EC2 P-256 ES256 COSE key.
func coseToJWK(b []byte) (crypto.JWK, error) {
	v, _, err := decodeCBOR(b)
	if err != nil {
		return crypto.JWK{}, err
	}
	m, ok := v.(map[any]any)
	if !ok {
		return crypto.JWK{}, errors.New("COSE key is not a map")
	}
	if m[int64(1)] != int64(2) || m[int64(3)] != int64(-7) || m[int64(-1)] != int64(1) {
		return crypto.JWK{}, errors.New("only ES256 (EC2, P-256) passkeys are supported")
	}
	x, ok1 := m[int64(-2)].([]byte)
	y, ok2 := m[int64(-3)].([]byte)
	if !ok1 || !ok2 || len(x) != 32 || len(y) != 32 {
		return crypto.JWK{}, errors.New("bad EC2 coordinates")
	}
	j := crypto.JWK{Kty: "EC", Crv: "P-256", X: b64.EncodeToString(x), Y: b64.EncodeToString(y)}
	if _, err := crypto.ParseJWK(j); err != nil {
		return crypto.JWK{}, err
	}
	return j, nil
}

// Credential is a registered passkey.
type Credential struct {
	ID        string // base64url credential id
	JWK       crypto.JWK
	SignCount uint32
}

// RegistrationJSON is PublicKeyCredential.toJSON() of a create() call.
type RegistrationJSON struct {
	ID       string `json:"id"`
	RawID    string `json:"rawId"`
	Type     string `json:"type"`
	Response struct {
		ClientDataJSON    string `json:"clientDataJSON"`
		AttestationObject string `json:"attestationObject"`
	} `json:"response"`
}

// VerifyRegistration checks a create() response against the challenge the
// server issued. Attestation statements are not verified (attestation
// "none" is requested): the server trusts the person's own authenticator.
func (rp RP) VerifyRegistration(r RegistrationJSON, challenge string) (*Credential, error) {
	if r.Type != "public-key" {
		return nil, errors.New("type must be public-key")
	}
	cdj, err := Decode(r.Response.ClientDataJSON)
	if err != nil {
		return nil, errors.New("clientDataJSON is not base64url")
	}
	if err := rp.checkClientData(cdj, "webauthn.create", challenge); err != nil {
		return nil, err
	}
	ao, err := Decode(r.Response.AttestationObject)
	if err != nil {
		return nil, errors.New("attestationObject is not base64url")
	}
	v, _, err := decodeCBOR(ao)
	if err != nil {
		return nil, fmt.Errorf("attestationObject: %w", err)
	}
	m, ok := v.(map[any]any)
	if !ok {
		return nil, errors.New("attestationObject is not a map")
	}
	ad, ok := m["authData"].([]byte)
	if !ok {
		return nil, errors.New("attestationObject has no authData")
	}
	a, err := parseAuthData(ad, true)
	if err != nil {
		return nil, err
	}
	if err := rp.checkAuthData(a); err != nil {
		return nil, err
	}
	id := b64.EncodeToString(a.credID)
	if strings.TrimRight(r.ID, "=") != id {
		return nil, errors.New("the credential id does not match authData")
	}
	j, err := coseToJWK(a.coseKey)
	if err != nil {
		return nil, err
	}
	return &Credential{ID: id, JWK: j, SignCount: a.signCount}, nil
}

// Assertion is a get() response, as HILP carries it in a proof.
type Assertion struct {
	Type              string `json:"type,omitempty"` // "webauthn", optional
	CredentialID      string `json:"credential_id"`
	ClientDataJSON    string `json:"client_data_json"`
	AuthenticatorData string `json:"authenticator_data"`
	Signature         string `json:"signature"`
}

// Challenge is the WebAuthn challenge that binds an assertion to a payload:
// base64url(SHA-256(payload)).
func Challenge(payload []byte) string {
	sum := sha256.Sum256(payload)
	return b64.EncodeToString(sum[:])
}

// VerifyAssertion checks a get() response made with credential pub over
// challenge, and returns the authenticator's new signature counter.
func (rp RP) VerifyAssertion(as Assertion, pub *ecdsa.PublicKey, challenge string, prevCount uint32) (uint32, error) {
	cdj, err1 := Decode(as.ClientDataJSON)
	ad, err2 := Decode(as.AuthenticatorData)
	if err1 != nil || err2 != nil {
		return 0, errors.New("client_data_json and authenticator_data are base64url")
	}
	if err := rp.checkClientData(cdj, "webauthn.get", challenge); err != nil {
		return 0, err
	}
	a, err := parseAuthData(ad, false)
	if err != nil {
		return 0, err
	}
	if err := rp.checkAuthData(a); err != nil {
		return 0, err
	}
	h := sha256.Sum256(cdj)
	signed := append(append([]byte{}, ad...), h[:]...)
	if !crypto.VerifyES256(pub, signed, as.Signature) {
		return 0, errors.New("the passkey signature does not verify")
	}
	// Synced passkeys report 0; a counter that goes backwards means a clone.
	if a.signCount != 0 && a.signCount <= prevCount {
		return 0, errors.New("the authenticator's counter went backwards")
	}
	return a.signCount, nil
}

// ---- A minimal CBOR decoder (RFC 8949): what attestation objects and COSE
// keys use. No floats, tags or indefinite lengths. ----

func decodeCBOR(b []byte) (any, int, error) { return decodeCBORDepth(b, 0) }

// maxCBORDepth is far more than an attestation object needs (3 levels).
// RFC 8949 section 10: a decoder must bound the resources input can make it
// use.
const maxCBORDepth = 8

func decodeCBORDepth(b []byte, depth int) (any, int, error) {
	if depth > maxCBORDepth {
		return nil, 0, errors.New("cbor: nested too deeply")
	}
	if len(b) == 0 {
		return nil, 0, errors.New("cbor: empty")
	}
	major, info := b[0]>>5, b[0]&0x1f
	n, off, err := cborArg(b, info)
	if err != nil {
		return nil, 0, err
	}
	switch major {
	case 0:
		if n > 1<<62 {
			return nil, 0, errors.New("cbor: integer too large")
		}
		return int64(n), off, nil
	case 1:
		if n > 1<<62 {
			return nil, 0, errors.New("cbor: integer too large")
		}
		return -1 - int64(n), off, nil
	case 2, 3:
		if uint64(len(b)-off) < n {
			return nil, 0, errors.New("cbor: string truncated")
		}
		s := b[off : off+int(n)]
		if major == 3 {
			return string(s), off + int(n), nil
		}
		return append([]byte{}, s...), off + int(n), nil
	case 4:
		// Every element takes at least one byte: never reserve room for
		// more than the input can hold.
		if n > 1024 || n > uint64(len(b)-off) {
			return nil, 0, errors.New("cbor: array too long")
		}
		arr := make([]any, 0, n)
		for i := uint64(0); i < n; i++ {
			v, used, err := decodeCBORDepth(b[off:], depth+1)
			if err != nil {
				return nil, 0, err
			}
			arr = append(arr, v)
			off += used
		}
		return arr, off, nil
	case 5:
		if n > 1024 || 2*n > uint64(len(b)-off) {
			return nil, 0, errors.New("cbor: map too long")
		}
		m := make(map[any]any, n)
		for i := uint64(0); i < n; i++ {
			k, used, err := decodeCBORDepth(b[off:], depth+1)
			if err != nil {
				return nil, 0, err
			}
			off += used
			v, used, err := decodeCBORDepth(b[off:], depth+1)
			if err != nil {
				return nil, 0, err
			}
			off += used
			switch k.(type) {
			case int64, string:
				m[k] = v
			default:
				return nil, 0, errors.New("cbor: unsupported map key")
			}
		}
		return m, off, nil
	case 7:
		switch info {
		case 20:
			return false, 1, nil
		case 21:
			return true, 1, nil
		case 22:
			return nil, 1, nil
		}
	}
	return nil, 0, fmt.Errorf("cbor: unsupported item 0x%02x", b[0])
}

func cborArg(b []byte, info byte) (uint64, int, error) {
	switch {
	case info < 24:
		return uint64(info), 1, nil
	case info == 24 && len(b) >= 2:
		return uint64(b[1]), 2, nil
	case info == 25 && len(b) >= 3:
		return uint64(binary.BigEndian.Uint16(b[1:3])), 3, nil
	case info == 26 && len(b) >= 5:
		return uint64(binary.BigEndian.Uint32(b[1:5])), 5, nil
	case info == 27 && len(b) >= 9:
		return binary.BigEndian.Uint64(b[1:9]), 9, nil
	}
	return 0, 0, errors.New("cbor: bad length")
}
