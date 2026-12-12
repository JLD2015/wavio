package webauthn

import (
	"bytes"
	"runtime"
	"testing"
)

// A small attestation object must not make the decoder allocate much more
// than its own size: nested 1024-entry map headers (3 bytes each) used to
// reserve a 1024-entry map apiece before reading any entry, so 192 KiB of
// input (inside the 256 KiB body limit) allocated gigabytes, past hilpd's
// MemoryMax.
func TestCBORAllocationIsBounded(t *testing.T) {
	for _, head := range [][]byte{{0xb9, 0x04, 0x00}, {0x99, 0x04, 0x00}} { // map(1024), array(1024)
		in := bytes.Repeat(head, 64<<10)
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		_, _, err := decodeCBOR(in)
		runtime.ReadMemStats(&after)
		if err == nil {
			t.Errorf("% x...: decoded without an error", head)
		}
		if got := after.TotalAlloc - before.TotalAlloc; got > 8<<20 {
			t.Errorf("% x...: decoding %d KiB allocated %d MiB", head, len(in)>>10, got>>20)
		}
	}
}

// Nesting is bounded, and the structures a real attestation object uses still
// decode.
func TestCBORDepthLimit(t *testing.T) {
	deep := append(bytes.Repeat([]byte{0x81}, 9), 0x01) // [[[[[[[[[1]]]]]]]]]
	if _, _, err := decodeCBOR(deep); err == nil {
		t.Error("9 levels of nesting decoded")
	}
	ok := append(bytes.Repeat([]byte{0x81}, 8), 0x01)
	if _, _, err := decodeCBOR(ok); err != nil {
		t.Errorf("8 levels: %v", err)
	}
	// {"fmt": "none", "attStmt": {}, "authData": h'00'}
	ao := []byte{0xa3, 0x63, 'f', 'm', 't', 0x64, 'n', 'o', 'n', 'e', 0x67, 'a', 't', 't', 'S', 't', 'm', 't', 0xa0, 0x68, 'a', 'u', 't', 'h', 'D', 'a', 't', 'a', 0x41, 0x00}
	v, n, err := decodeCBOR(ao)
	if err != nil || n != len(ao) || len(v.(map[any]any)) != 3 {
		t.Errorf("attestation object: %v %d %v", v, n, err)
	}
}
