package server

import (
	"context"
	"net/http"
	"net/url"
	"testing"
)

func refreshWorks(e *env, a *app) bool {
	resp, err := http.PostForm(e.ts.URL+"/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {a.refresh}, "client_id": {a.clientID}})
	if err != nil {
		e.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

// A password reset through a setup link signs every device out.
func TestPasswordResetEndsSessions(t *testing.T) {
	e := newEnv(t)
	phone := e.signIn("iPhone")
	phone.enroll()
	link, err := e.admin.IssueSetupLink(context.Background(), e.ts.URL, principal, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := e.setupPost(link.URL, url.Values{"password": {"a brand new password"}, "password2": {"a brand new password"}}); code != 200 {
		t.Fatalf("reset %d", code)
	}
	if refreshWorks(e, phone) {
		t.Fatal("a refresh token issued before the password reset still works")
	}
	if code := e.do("GET", "/client/v1/sync", phone.token, nil, nil); code != 401 {
		t.Fatalf("an access token issued before the reset still works: %d", code)
	}
}

// hilpd principal password does the same.
func TestSetPasswordEndsSessions(t *testing.T) {
	e := newEnv(t)
	phone := e.signIn("iPhone")
	phone.enroll()
	if err := e.admin.SetPassword(context.Background(), principal, "another new password"); err != nil {
		t.Fatal(err)
	}
	if refreshWorks(e, phone) {
		t.Fatal("a refresh token issued before the new password still works")
	}
}
