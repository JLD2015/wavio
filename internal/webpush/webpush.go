// Package webpush sends Web Push messages (RFC 8030) with VAPID server
// identification (RFC 8292) and aes128gcm payload encryption (RFC 8291), so
// the HILP server can wake its PWA on any browser, iOS Safari included,
// with no Apple or Google credentials. Only the browser can read a payload.
package webpush

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

var b64 = base64.RawURLEncoding

// decode accepts base64url with or without padding (browsers differ).
func decode(s string) ([]byte, error) {
	for len(s)%4 != 0 && len(s) > 0 && s[len(s)-1] == '=' {
		s = s[:len(s)-1]
	}
	b, err := b64.DecodeString(trimPad(s))
	if err != nil {
		return base64.StdEncoding.DecodeString(s)
	}
	return b, nil
}

func trimPad(s string) string {
	for len(s) > 0 && s[len(s)-1] == '=' {
		s = s[:len(s)-1]
	}
	return s
}

// VAPID is the server's application server key pair.
type VAPID struct {
	priv *ecdsa.PrivateKey
}

// NewVAPID makes a key pair; Bytes and LoadVAPID store and restore it.
func NewVAPID() (*VAPID, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	return &VAPID{priv: k}, nil
}

func (v *VAPID) Bytes() []byte { return v.priv.D.FillBytes(make([]byte, 32)) }

func LoadVAPID(d []byte) (*VAPID, error) {
	if len(d) != 32 {
		return nil, errors.New("vapid key must be 32 bytes")
	}
	k, err := ecdh.P256().NewPrivateKey(d)
	if err != nil {
		return nil, err
	}
	pub := k.PublicKey().Bytes()
	return &VAPID{priv: &ecdsa.PrivateKey{
		PublicKey: ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(pub[1:33]), Y: new(big.Int).SetBytes(pub[33:])},
		D:         new(big.Int).SetBytes(d),
	}}, nil
}

// PublicKey is the uncompressed point, base64url: the applicationServerKey
// a browser's pushManager.subscribe needs.
func (v *VAPID) PublicKey() string {
	pub, _ := v.priv.PublicKey.ECDH()
	return b64.EncodeToString(pub.Bytes())
}

// header returns the Authorization header for an endpoint (RFC 8292).
func (v *VAPID) header(endpoint, subject string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	h, _ := json.Marshal(map[string]string{"typ": "JWT", "alg": "ES256"})
	c, _ := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": now.Add(12 * time.Hour).Unix(), "sub": subject})
	in := b64.EncodeToString(h) + "." + b64.EncodeToString(c)
	sum := sha256.Sum256([]byte(in))
	r, s, err := ecdsa.Sign(rand.Reader, v.priv, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + in + "." + b64.EncodeToString(sig) + ", k=" + v.PublicKey(), nil
}

// Subscription is what the browser's PushSubscription.toJSON() gives.
type Subscription struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
}

// Check validates the subscription's keys.
func (s Subscription) Check() error {
	ua, err := decode(s.P256dh)
	if err != nil {
		return errors.New("p256dh is not base64url")
	}
	if _, err := ecdh.P256().NewPublicKey(ua); err != nil {
		return errors.New("p256dh is not a P-256 public key")
	}
	auth, err := decode(s.Auth)
	if err != nil || len(auth) != 16 {
		return errors.New("auth must be 16 bytes, base64url")
	}
	return nil
}

// Encrypt makes an aes128gcm body for one subscription (RFC 8291 section 3,
// RFC 8188). asPriv and salt are random; tests pass fixed ones.
func Encrypt(sub Subscription, plaintext []byte, asPriv *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	uaBytes, err := decode(sub.P256dh)
	if err != nil {
		return nil, err
	}
	ua, err := ecdh.P256().NewPublicKey(uaBytes)
	if err != nil {
		return nil, err
	}
	auth, err := decode(sub.Auth)
	if err != nil || len(auth) != 16 {
		return nil, errors.New("bad auth secret")
	}
	if asPriv == nil {
		if asPriv, err = ecdh.P256().GenerateKey(rand.Reader); err != nil {
			return nil, err
		}
	}
	if salt == nil {
		salt = make([]byte, 16)
		rand.Read(salt)
	}
	asPub := asPriv.PublicKey().Bytes()
	shared, err := asPriv.ECDH(ua)
	if err != nil {
		return nil, err
	}
	prkKey, _ := hkdf.Extract(sha256.New, shared, auth)
	ikm, _ := hkdf.Expand(sha256.New, prkKey, "WebPush: info\x00"+string(uaBytes)+string(asPub), 32)
	prk, _ := hkdf.Extract(sha256.New, ikm, salt)
	cek, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	if len(plaintext) > 3900 {
		return nil, errors.New("payload too large for one record")
	}
	rec := append(append([]byte{}, plaintext...), 0x02) // last-record delimiter, no padding
	ct := gcm.Seal(nil, nonce, rec, nil)
	var hdr bytes.Buffer
	hdr.Write(salt)
	binary.Write(&hdr, binary.BigEndian, uint32(4096))
	hdr.WriteByte(byte(len(asPub)))
	hdr.Write(asPub)
	return append(hdr.Bytes(), ct...), nil
}

// ErrGone means the subscription no longer exists; delete it.
var ErrGone = errors.New("subscription gone")

// Send encrypts payload and posts it to the subscription's endpoint.
// urgency is an RFC 8030 value: very-low, low, normal or high.
func Send(ctx context.Context, client *http.Client, v *VAPID, subject string, sub Subscription, payload []byte, urgency string, ttl time.Duration) error {
	body, err := Encrypt(sub, payload, nil, nil)
	if err != nil {
		return err
	}
	auth, err := v.header(sub.Endpoint, subject, time.Now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.Itoa(int(ttl.Seconds())))
	req.Header.Set("Urgency", urgency)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	switch {
	case resp.StatusCode == 404 || resp.StatusCode == 410:
		return ErrGone
	case resp.StatusCode >= 300:
		return fmt.Errorf("push service returned %d", resp.StatusCode)
	}
	return nil
}
