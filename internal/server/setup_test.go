package server

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jld2015/wavio/internal/crypto"
)

func (e *env) setupGet(link string) (int, string) {
	e.t.Helper()
	resp, err := http.Get(link)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (e *env) setupPost(link string, form url.Values) (int, string) {
	e.t.Helper()
	resp, err := http.PostForm(link, form)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (e *env) passwordOK(addr, pw string) bool {
	var h string
	if err := e.srv.db.QueryRow(`SELECT password_hash FROM principals WHERE id = ?`, addr).Scan(&h); err != nil {
		return false
	}
	return crypto.CheckPassword(h, pw)
}

func TestSetupLinkFirstAccount(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.admin.IssueSetupLink(ctx, e.ts.URL, "", "admin"); err == nil {
		t.Fatal("a first-account link was issued although an account exists")
	}
	e.srv.db.Exec(`DELETE FROM principals`)

	link, err := e.admin.IssueSetupLink(ctx, e.ts.URL, "", "startup")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(link.URL, e.ts.URL+"/setup/hsl_") || link.Reset || !link.Expires.Equal(e.clk.Now().UTC().Add(SetupLinkTTL)) {
		t.Fatalf("link: %+v", link)
	}
	var stored int
	e.srv.db.QueryRow(`SELECT COUNT(*) FROM setup_links WHERE hash = ?`, strings.TrimPrefix(link.URL, e.ts.URL+"/setup/")).Scan(&stored)
	if stored != 0 {
		t.Fatal("the token itself is stored; only its hash should be")
	}

	// Opening it (or a messenger's link preview) doesn't use it up.
	for i := 0; i < 2; i++ {
		if code, page := e.setupGet(link.URL); code != 200 || !strings.Contains(page, "Create account") || !strings.Contains(page, `autocomplete="new-password"`) {
			t.Fatalf("setup page: %d %s", code, page)
		}
	}

	// Mistakes keep the link and show the form again.
	for _, f := range []url.Values{
		{"address": {"sam@fernhill.example"}, "password": {"short"}, "password2": {"short"}},
		{"address": {"sam@fernhill.example"}, "password": {password}, "password2": {password + "x"}},
		{"address": {"not an address"}, "password": {password}, "password2": {password}},
	} {
		if code, page := e.setupPost(link.URL, f); code != 400 || !strings.Contains(page, `class="err"`) {
			t.Fatalf("bad form: %d %s", code, page)
		}
	}

	code, page := e.setupPost(link.URL, url.Values{"address": {"Sam@Fernhill.example"}, "name": {"Sam"}, "password": {password}, "password2": {password}})
	if code != 200 || !strings.Contains(page, "set up") || !strings.Contains(page, "/app/?address=sam%40fernhill.example") {
		t.Fatalf("setup: %d %s", code, page)
	}
	if !e.passwordOK(principal, password) {
		t.Fatal("the account was not created with the password")
	}
	var settings string
	e.srv.db.QueryRow(`SELECT settings FROM principals WHERE id = ?`, principal).Scan(&settings)
	if !strings.Contains(settings, "Africa/Johannesburg") {
		t.Fatalf("settings: %s", settings)
	}

	// Single use.
	if code, _ := e.setupGet(link.URL); code != 410 {
		t.Fatalf("used link still opens: %d", code)
	}
	if code, _ := e.setupPost(link.URL, url.Values{"address": {"eve@evil.example"}, "password": {password}, "password2": {password}}); code != 410 {
		t.Fatalf("used link still works: %d", code)
	}

	// The new account signs in as usual and enrolls its first device.
	a := e.signInPWA("iPhone")
	if a.token == "" {
		t.Fatal("no token")
	}
}

func TestSetupLinkOnlyWhileNoAccount(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.srv.db.Exec(`DELETE FROM principals`)
	l1, _ := e.admin.IssueSetupLink(ctx, e.ts.URL, "", "startup")
	l2, _ := e.admin.IssueSetupLink(ctx, e.ts.URL, "", "startup")
	if code, _ := e.setupPost(l1.URL, url.Values{"address": {principal}, "password": {password}, "password2": {password}}); code != 200 {
		t.Fatalf("setup: %d", code)
	}
	// The second first-account link dies once an account exists.
	code, page := e.setupPost(l2.URL, url.Values{"address": {"eve@evil.example"}, "password": {password}, "password2": {password}})
	if code != 410 || !strings.Contains(page, "already has an account") {
		t.Fatalf("second link: %d %s", code, page)
	}
	var n int
	e.srv.db.QueryRow(`SELECT COUNT(*) FROM principals`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d accounts", n)
	}
}

func TestSetupLinkExpires(t *testing.T) {
	e := newEnv(t)
	e.srv.db.Exec(`DELETE FROM principals`)
	link, _ := e.admin.IssueSetupLink(context.Background(), e.ts.URL, "", "startup")
	e.clk.Add(SetupLinkTTL + time.Second)
	if code, _ := e.setupGet(link.URL); code != 410 {
		t.Fatalf("expired link opens: %d", code)
	}
	if code, _ := e.setupPost(link.URL, url.Values{"address": {principal}, "password": {password}, "password2": {password}}); code != 410 {
		t.Fatalf("expired link works: %d", code)
	}
	if code, _ := e.setupGet(e.ts.URL + "/setup/hsl_made-up"); code != 410 {
		t.Fatalf("made-up link: %d", code)
	}
}

func TestSetupLinkForAddress(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	// For an existing account: a new password, and only for that address.
	reset, err := e.admin.IssueSetupLink(ctx, e.ts.URL, principal, "admin")
	if err != nil || !reset.Reset {
		t.Fatalf("reset link: %+v %v", reset, err)
	}
	if code, page := e.setupGet(reset.URL); code != 200 || !strings.Contains(page, "Choose a new password") || !strings.Contains(page, "readonly") {
		t.Fatalf("reset page: %d %s", code, page)
	}
	const newPW = "another long password"
	code, page := e.setupPost(reset.URL, url.Values{"address": {"eve@evil.example"}, "password": {newPW}, "password2": {newPW}})
	if code != 200 || !strings.Contains(page, "Password changed") {
		t.Fatalf("reset: %d %s", code, page)
	}
	if !e.passwordOK(principal, newPW) || e.passwordOK("eve@evil.example", newPW) {
		t.Fatal("the reset changed the wrong account")
	}

	// For a new address: the operator may add a second account.
	add, err := e.admin.IssueSetupLink(ctx, e.ts.URL, "otto@fernhill.example", "admin")
	if err != nil || add.Reset {
		t.Fatalf("add link: %+v %v", add, err)
	}
	if code, _ := e.setupPost(add.URL, url.Values{"name": {"Otto"}, "password": {newPW}, "password2": {newPW}}); code != 200 {
		t.Fatalf("add: %d", code)
	}
	if !e.passwordOK("otto@fernhill.example", newPW) {
		t.Fatal("the account was not added")
	}

	if _, err := e.admin.IssueSetupLink(ctx, e.ts.URL, "nope", "admin"); err == nil {
		t.Fatal("a link for a bad address")
	}
	if _, err := e.admin.IssueSetupLink(ctx, "", principal, "admin"); err == nil {
		t.Fatal("a link without the public URL")
	}
}
