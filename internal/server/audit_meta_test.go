package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/jld2015/wavio/internal/ids"
)

// W-15: the public sign-in page cached every client_id it was sent, failures
// included and of any length, so anonymous requests grew the server's memory
// without bound.
func TestMetadataCacheIsBounded(t *testing.T) {
	e := newEnv(t)
	pad := strings.Repeat("a", 64<<10)
	for i := 0; i < 50; i++ {
		id := "http://127.0.0.1:1/" + pad + "/" + ids.Short("")
		q := url.Values{"response_type": {"code"}, "client_id": {id}, "redirect_uri": {"x:/"}, "code_challenge": {strings.Repeat("A", 43)}, "code_challenge_method": {"S256"}}
		resp, err := http.Get(e.ts.URL + "/oauth/authorize?" + q.Encode())
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	e.srv.meta.mu.Lock()
	keyBytes := 0
	for k := range e.srv.meta.entries {
		keyBytes += len(k)
	}
	e.srv.meta.mu.Unlock()
	if keyBytes > 64<<10 {
		t.Fatalf("50 anonymous requests left %d KiB of client ids in the cache", keyBytes>>10)
	}
	for i := 0; i < 600; i++ {
		e.srv.clientMetadata(context.Background(), "http://127.0.0.1:1/"+ids.Short(""))
	}
	e.srv.meta.mu.Lock()
	n := len(e.srv.meta.entries)
	e.srv.meta.mu.Unlock()
	if n > 256 {
		t.Fatalf("the metadata cache holds %d entries", n)
	}
}
