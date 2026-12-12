package server

import (
	"html"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Anyone can post the sign-in form, and each check is 600,000 PBKDF2
// rounds: made-up addresses (never throttled) must not run them all at once.
func TestSignInPasswordChecksAreLimited(t *testing.T) {
	e := newEnv(t)
	var running, most atomic.Int32
	real := checkPassword
	checkPassword = func(hash, pw string) bool {
		n := running.Add(1)
		for {
			m := most.Load()
			if n <= m || most.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(40 * time.Millisecond)
		running.Add(-1)
		return false
	}
	t.Cleanup(func() { checkPassword = real })

	q := url.Values{"response_type": {"code"}, "client_id": {e.srv.pwaClientID()}, "redirect_uri": {e.ts.URL + "/app/callback"},
		"code_challenge": {strings.Repeat("A", 43)}, "code_challenge_method": {"S256"}, "state": {"s"}, "scope": {"hilp"}}
	resp, err := http.Get(e.ts.URL + "/oauth/authorize?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	form := url.Values{}
	for _, m := range hiddenRe.FindAllStringSubmatch(string(page), -1) {
		form.Set(m[1], html.UnescapeString(m[2]))
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			f := url.Values{}
			for k, v := range form {
				f[k] = v
			}
			f.Set("address", "nobody"+string(rune('a'+i))+"@example.com")
			f.Set("password", "wrong")
			f.Set("action", "allow")
			if r, err := http.PostForm(e.ts.URL+"/oauth/authorize", f); err == nil {
				r.Body.Close()
			}
		}(i)
	}
	wg.Wait()
	if m := most.Load(); m > passwordChecks {
		t.Fatalf("%d password checks ran at once (limit %d)", m, passwordChecks)
	}
	if m := most.Load(); m == 0 {
		t.Fatal("no password check ran: the form posts failed")
	}
}
