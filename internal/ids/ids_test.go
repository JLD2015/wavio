package ids

import (
	"testing"
	"time"
)

func TestULID(t *testing.T) {
	a := ULIDAt(time.UnixMilli(1))
	if !ValidULID(a) {
		t.Fatalf("invalid %s", a)
	}
	if a[:10] != "0000000001" {
		t.Fatalf("timestamp prefix wrong: %s", a)
	}
	b := NewULID()
	if !ValidULID(b) || a >= b {
		t.Fatalf("ordering: %s %s", a, b)
	}
	if ValidULID("01jf3q8z5w7g2k4m9p6r1t3v5x") || ValidULID("8ZZZZZZZZZZZZZZZZZZZZZZZZZ") {
		t.Fatal("accepted invalid")
	}
}
