// Package ids makes and checks the identifiers HILP uses: ULIDs for Asks,
// events and responses, and opaque random tokens.
package ids

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"regexp"
	"time"
)

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

var ulidRe = regexp.MustCompile(`^[0-7][0-9A-HJKMNP-TV-Z]{25}$`)

// NewULID returns a new ULID (https://github.com/ulid/spec) for the current time.
func NewULID() string { return ULIDAt(time.Now()) }

// ULIDAt returns a ULID with the given timestamp and 80 random bits.
func ULIDAt(t time.Time) string {
	var b [16]byte
	ms := uint64(t.UnixMilli())
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], ms)
	copy(b[:6], ts[2:])
	if _, err := rand.Read(b[6:]); err != nil {
		panic(err)
	}
	return encode(b)
}

func encode(b [16]byte) string {
	// 128 bits -> 26 base32 chars (first char holds 3 bits).
	out := make([]byte, 26)
	var hi, lo uint64
	hi = binary.BigEndian.Uint64(b[:8])
	lo = binary.BigEndian.Uint64(b[8:])
	for i := 25; i >= 0; i-- {
		out[i] = crockford[lo&31]
		lo = (lo >> 5) | (hi << 59)
		hi >>= 5
	}
	return string(out)
}

// ValidULID reports whether s is a canonical (upper-case) ULID.
func ValidULID(s string) bool { return ulidRe.MatchString(s) }

// Token returns a random token with the given prefix, such as "hat_".
func Token(prefix string) string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b[:])
}

// Short returns a short random id with the given prefix, such as "dev_".
func Short(prefix string) string {
	var b [10]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(b[:])
}

// Hash returns the hex SHA-256 of a token, which is what the store keeps.
func Hash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}
