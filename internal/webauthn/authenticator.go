package webauthn

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"

	"github.com/jld2015/wavio/internal/crypto"
)

// SoftAuthenticator is a software passkey for tests and tools: it produces
// the same bytes a platform authenticator would. Never use it for real.
type SoftAuthenticator struct {
	RP     RP
	Key    *ecdsa.PrivateKey
	CredID []byte
	Count  uint32
}

func NewSoftAuthenticator(rp RP) *SoftAuthenticator {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	id := make([]byte, 16)
	rand.Read(id)
	return &SoftAuthenticator{RP: rp, Key: k, CredID: id}
}

func (s *SoftAuthenticator) ID() string { return b64.EncodeToString(s.CredID) }

func (s *SoftAuthenticator) authData(withCred bool) []byte {
	h := sha256.Sum256([]byte(s.RP.ID))
	b := append([]byte{}, h[:]...)
	flags := byte(flagUP | flagUV)
	if withCred {
		flags |= flagAT
	}
	b = append(b, flags)
	b = binary.BigEndian.AppendUint32(b, s.Count)
	if withCred {
		b = append(b, make([]byte, 16)...) // AAGUID
		b = binary.BigEndian.AppendUint16(b, uint16(len(s.CredID)))
		b = append(b, s.CredID...)
		j := crypto.PublicJWK(s.Key)
		x, _ := Decode(j.X)
		y, _ := Decode(j.Y)
		// {1: 2, 3: -7, -1: 1, -2: x, -3: y}
		b = append(b, 0xa5, 0x01, 0x02, 0x03, 0x26, 0x20, 0x01, 0x21, 0x58, 0x20)
		b = append(b, x...)
		b = append(b, 0x22, 0x58, 0x20)
		b = append(b, y...)
	}
	return b
}

func (s *SoftAuthenticator) clientData(typ, challenge string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": s.RP.Origin, "crossOrigin": false})
	return b
}

// Create answers navigator.credentials.create().
func (s *SoftAuthenticator) Create(challenge string) RegistrationJSON {
	ad := s.authData(true)
	// {"fmt": "none", "attStmt": {}, "authData": ad}
	ao := []byte{0xa3, 0x63, 'f', 'm', 't', 0x64, 'n', 'o', 'n', 'e', 0x67, 'a', 't', 't', 'S', 't', 'm', 't', 0xa0, 0x68, 'a', 'u', 't', 'h', 'D', 'a', 't', 'a', 0x59}
	ao = binary.BigEndian.AppendUint16(ao, uint16(len(ad)))
	ao = append(ao, ad...)
	var r RegistrationJSON
	r.ID, r.RawID, r.Type = s.ID(), s.ID(), "public-key"
	r.Response.ClientDataJSON = b64.EncodeToString(s.clientData("webauthn.create", challenge))
	r.Response.AttestationObject = b64.EncodeToString(ao)
	return r
}

// Get answers navigator.credentials.get() for a challenge.
func (s *SoftAuthenticator) Get(challenge string) Assertion {
	s.Count++
	ad := s.authData(false)
	cd := s.clientData("webauthn.get", challenge)
	h := sha256.Sum256(cd)
	msg := append(append([]byte{}, ad...), h[:]...)
	return Assertion{CredentialID: s.ID(), ClientDataJSON: b64.EncodeToString(cd), AuthenticatorData: b64.EncodeToString(ad), Signature: crypto.SignES256(s.Key, msg)}
}
