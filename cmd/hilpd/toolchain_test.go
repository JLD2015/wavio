package main

import (
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// minGo is the oldest Go release hilpd may be built with: a supported line
// with no known standard-library vulnerability that hilpd reaches
// (govulncheck). go.mod's toolchain line makes `go build` and `go test` use
// at least this; the weekly code audit raises both together.
const minGo = "go1.27.5"

func goVersion(v string) [3]int {
	var out [3]int
	v, _, _ = strings.Cut(strings.TrimPrefix(v, "go"), " ")
	v, _, _ = strings.Cut(v, "-") // go1.28-devel_...
	for i, p := range strings.SplitN(v, ".", 3) {
		n, _ := strconv.Atoi(p)
		out[i] = n
	}
	return out
}

func TestToolchainIsSupported(t *testing.T) {
	got, want := goVersion(runtime.Version()), goVersion(minGo)
	for i := range got {
		if got[i] != want[i] {
			if got[i] < want[i] {
				t.Fatalf("built with %s; hilpd needs %s or newer (go.mod's toolchain line): older releases have known vulnerabilities hilpd reaches", runtime.Version(), minGo)
			}
			return
		}
	}
}
