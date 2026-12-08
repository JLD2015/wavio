package server

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jld2015/wavio/internal/crypto"
	"github.com/jld2015/wavio/internal/ids"
	"github.com/jld2015/wavio/internal/model"
	"github.com/jld2015/wavio/internal/store"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Set(t time.Time)     { c.mu.Lock(); c.t = t; c.mu.Unlock() }
func (c *clock) Add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

type env struct {
	t       *testing.T
	srv     *Server
	ts      *httptest.Server
	clk     *clock
	admin   *Admin
	appMeta *httptest.Server
	gw      *httptest.Server
	pushes  chan GatewayNotification
}

const principal = "sam@fernhill.example"
const password = "a long test password"

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "hilp.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	sast := time.FixedZone("SAST", 2*3600)
	clk := &clock{t: time.Date(2026, 12, 8, 10, 0, 0, 0, sast)}
	e := &env{t: t, clk: clk, pushes: make(chan GatewayNotification, 100)}
	e.srv, err = New(db, Config{Dev: true, Now: clk.Now, HTTPClient: &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}})
	if err != nil {
		t.Fatal(err)
	}
	e.ts = httptest.NewServer(e.srv.Handler())
	t.Cleanup(e.ts.Close)
	e.srv.cfg.PublicURL = e.ts.URL
	e.admin = &Admin{DB: db, Now: clk.Now}

	var appURL string
	e.appMeta = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(ClientMetadata{ClientID: appURL + "/app.json", ClientName: "HILP for iPhone", RedirectURIs: []string{"com.example.hilp:/oauth"}})
	}))
	appURL = e.appMeta.URL
	t.Cleanup(e.appMeta.Close)
	e.gw = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var n GatewayNotification
		json.NewDecoder(r.Body).Decode(&n)
		e.pushes <- n
		w.Write([]byte(`{"rejected":[]}`))
	}))
	t.Cleanup(e.gw.Close)

	ctx := context.Background()
	if err := e.admin.AddPrincipal(ctx, principal, "Sam", password); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) clientID() string { return e.appMeta.URL + "/app.json" }

// do sends a JSON request and decodes the JSON answer into out.
func (e *env) do(method, path, token string, body any, out any) int {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.ts.URL+path, rd)
	req.Header.Set("HILP-Version", model.Version)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if out != nil && len(b) > 0 {
		if err := json.Unmarshal(b, out); err != nil {
			e.t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, b)
		}
	}
	if resp.StatusCode >= 400 && out == nil {
		e.t.Logf("%s %s: %d %s", method, path, resp.StatusCode, b)
	}
	return resp.StatusCode
}

type app struct {
	e        *env
	clientID string
	token    string
	refresh  string
	device   string
	key      *ecdsa.PrivateKey
	kid      string
}

var hiddenRe = regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`)

// signIn runs the OAuth 2.1 code flow with PKCE as a native app would.
func (e *env) signIn(deviceName string) *app {
	e.t.Helper()
	return e.signInAs(deviceName, e.clientID(), "com.example.hilp:/oauth", "HILP for iPhone")
}

// signInPWA signs in as the server's own PWA.
func (e *env) signInPWA(deviceName string) *app {
	e.t.Helper()
	return e.signInAs(deviceName, e.srv.pwaClientID(), e.ts.URL+"/app/callback", "Wavio")
}

func (e *env) signInAs(deviceName, clientID, redirect, appName string) *app {
	e.t.Helper()
	verifier := base64.RawURLEncoding.EncodeToString([]byte("a-very-long-pkce-verifier-for-testing-1234567890"))
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	q := url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "state": {"xyz"}, "scope": {"hilp"}}
	resp, err := http.Get(e.ts.URL + "/oauth/authorize?" + q.Encode())
	if err != nil {
		e.t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(page), appName) {
		e.t.Fatalf("authorize page: %d %s", resp.StatusCode, page)
	}
	form := url.Values{}
	for _, m := range hiddenRe.FindAllStringSubmatch(string(page), -1) {
		form.Set(m[1], html.UnescapeString(m[2]))
	}
	form.Set("address", principal)
	form.Set("password", password)
	form.Set("device_name", deviceName)
	form.Set("action", "allow")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err = client.PostForm(e.ts.URL+"/oauth/authorize", form)
	if err != nil {
		e.t.Fatal(err)
	}
	resp.Body.Close()
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != 303 || loc.Query().Get("code") == "" || loc.Query().Get("state") != "xyz" || loc.Query().Get("iss") != e.ts.URL {
		e.t.Fatalf("authorize post: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, err = http.PostForm(e.ts.URL+"/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")},
		"redirect_uri": {redirect}, "client_id": {clientID}, "code_verifier": {verifier}})
	if err != nil {
		e.t.Fatal(err)
	}
	var tok map[string]any
	json.NewDecoder(resp.Body).Decode(&tok)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		e.t.Fatalf("token: %d %v", resp.StatusCode, tok)
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	a := &app{e: e, clientID: clientID, token: tok["access_token"].(string), refresh: tok["refresh_token"].(string), device: tok["device_id"].(string), key: key}
	a.kid = crypto.Thumbprint(crypto.PublicJWK(key))
	return a
}

func (a *app) refreshTokens() {
	resp, err := http.PostForm(a.e.ts.URL+"/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {a.refresh}, "client_id": {a.clientID}})
	if err != nil {
		a.e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var tok map[string]any
	json.NewDecoder(resp.Body).Decode(&tok)
	if resp.StatusCode != 200 {
		a.e.t.Fatalf("refresh: %d %v", resp.StatusCode, tok)
	}
	a.token, a.refresh = tok["access_token"].(string), tok["refresh_token"].(string)
}

func (a *app) enroll() map[string]any {
	msg, _ := model.DevicePayload("hilp.device.enroll", principal, a.device, a.kid)
	var out map[string]any
	if code := a.e.do("PUT", "/client/v1/device/key", a.token, map[string]any{"jwk": crypto.PublicJWK(a.key), "signature": crypto.SignES256(a.key, msg)}, &out); code != 200 {
		a.e.t.Fatalf("enroll: %d %v", code, out)
	}
	return out
}

type syncResp struct {
	Cursor   string           `json:"cursor"`
	Asks     []AskView        `json:"asks"`
	Settings *Settings        `json:"settings"`
	Devices  []map[string]any `json:"devices"`
	Counts   map[string]int   `json:"counts"`
}

func (a *app) sync(since string) syncResp {
	var s syncResp
	if code := a.e.do("GET", "/client/v1/sync?since="+since, a.token, nil, &s); code != 200 {
		a.e.t.Fatalf("sync: %d", code)
	}
	return s
}

func (e *env) agent(id, name string) string {
	tok, err := e.admin.AddAgent(context.Background(), id, name, principal)
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

func (e *env) question(agent string) model.Ask {
	return model.Ask{HILP: model.Version, ID: ids.NewULID(), Agent: agent, Principal: principal, Topic: "server/audit", Kind: "question", Mode: "live",
		Title: "Restart the website container?", Facts: []model.Fact{{Text: "Memory at 94%", Source: "docker stats"}},
		Recommendation: &model.Recommendation{Option: "yes", Reason: "It frees memory and takes 5 seconds"},
		Answer:         &model.AnswerSpec{Type: "choice", Options: []model.Option{{ID: "yes", Label: "Yes"}, {ID: "no", Label: "No"}, {ID: "other", Label: "Something else", Text: "required"}}},
		Expires:        e.clk.Now().Add(48 * time.Hour)}
}

func (e *env) nextPush(t *testing.T) GatewayNotification {
	t.Helper()
	e.srv.WaitPushes()
	select {
	case n := <-e.pushes:
		return n
	case <-time.After(3 * time.Second):
		t.Fatal("no push")
	}
	return GatewayNotification{}
}

// findPush drains the pushes sent so far and returns the first that matches.
func (e *env) findPush(t *testing.T, match func(GatewayNotification) bool) GatewayNotification {
	t.Helper()
	e.srv.WaitPushes()
	var seen []GatewayNotification
	for {
		select {
		case n := <-e.pushes:
			if match(n) {
				return n
			}
			seen = append(seen, n)
		default:
			t.Fatalf("no matching push among %+v", seen)
		}
	}
}

func (e *env) noPush(t *testing.T) {
	t.Helper()
	e.srv.WaitPushes()
	select {
	case n := <-e.pushes:
		t.Fatalf("unexpected push %+v", n)
	default:
	}
}

func TestEndToEnd(t *testing.T) {
	e := newEnv(t)
	agentTok := e.agent("otto.server@fernhill.example", "Otto (servers)")

	// Discovery.
	var disc map[string]map[string]any
	e.do("GET", "/.well-known/hilp", "", nil, &disc)
	if disc["hilp"]["client_api"] != e.ts.URL+"/client/v1" {
		t.Fatalf("discovery %v", disc)
	}

	// Sign in, enroll the first device (trusted on first use), register push.
	phone := e.signIn("Jon's iPhone")
	if d := phone.enroll(); d["status"] != "verified" {
		t.Fatalf("first device should be verified: %v", d)
	}
	var pusher map[string]any
	if code := e.do("PUT", "/client/v1/pushers", phone.token, map[string]any{"kind": "gateway", "app_id": "com.example.hilp.ios", "pushkey": "apns-token-1", "url": e.gw.URL + "/_hilp/push/v1/notify"}, &pusher); code != 200 {
		t.Fatalf("pusher %d %v", code, pusher)
	}
	first := phone.sync("")

	// The agent asks; the server delivers and pushes a content-free wake-up.
	q := e.question("otto.server@fernhill.example")
	var created AskView
	if code := e.do("PUT", "/agent/v1/asks/"+q.ID, agentTok, q, &created); code != 201 || created.State != "delivered" {
		t.Fatalf("create: %d %s", code, created.State)
	}
	n := e.nextPush(t)
	b, _ := json.Marshal(n)
	if n.Notification.Ask != q.ID || n.Notification.Counts["open"] != 1 || strings.Contains(string(b), "Restart") || n.Notification.Devices[0].Pushkey != "apns-token-1" {
		t.Fatalf("push %s", b)
	}
	// Idempotent create; a different body under the same id is refused.
	if code := e.do("PUT", "/agent/v1/asks/"+q.ID, agentTok, q, nil); code != 200 {
		t.Fatalf("repeat create %d", code)
	}
	q2 := q
	q2.Title = "Something else"
	if code := e.do("PUT", "/agent/v1/asks/"+q.ID, agentTok, q2, nil); code != 422 {
		t.Fatalf("mismatch %d", code)
	}

	// The app syncs from its cursor and sees the Ask with the verified agent.
	s := phone.sync(first.Cursor)
	if len(s.Asks) != 1 || s.Asks[0].AgentInfo.Name != "Otto (servers)" || s.Asks[0].Recommendation.Option != "yes" {
		t.Fatalf("sync %+v", s)
	}
	e.do("POST", "/client/v1/asks/"+q.ID+"/seen", phone.token, nil, nil)

	// A choice that requires text is refused without it.
	bad := map[string]any{"outcome": "answered", "value": map[string]any{"option": "other"}, "at": e.clk.Now()}
	if code := e.do("PUT", "/client/v1/asks/"+q.ID+"/responses/"+ids.NewULID(), phone.token, bad, nil); code != 422 {
		t.Fatalf("missing text accepted: %d", code)
	}
	rid := ids.NewULID()
	ans := map[string]any{"outcome": "answered", "value": map[string]any{"option": "yes"}, "at": e.clk.Now(), "standing_rule": map[string]any{"text": "Always restart it above 90%"}}
	var answered AskView
	if code := e.do("PUT", "/client/v1/asks/"+q.ID+"/responses/"+rid, phone.token, ans, &answered); code != 201 || answered.State != "answered" || answered.Responses[0].Assurance != "A1" {
		t.Fatalf("respond %d %+v", code, answered)
	}
	// Offline retry of the same answer is harmless; a second answer is not.
	if code := e.do("PUT", "/client/v1/asks/"+q.ID+"/responses/"+rid, phone.token, ans, nil); code != 200 {
		t.Fatalf("retry %d", code)
	}
	if code := e.do("PUT", "/client/v1/asks/"+q.ID+"/responses/"+ids.NewULID(), phone.token, ans, nil); code != 409 {
		t.Fatalf("second answer %d", code)
	}

	// The agent syncs, reads the answer and the standing rule, and resolves.
	var ch struct {
		Cursor string      `json:"cursor"`
		Events []*eventRow `json:"events"`
	}
	e.do("GET", "/agent/v1/changes", agentTok, nil, &ch)
	var got *model.Response
	for _, ev := range ch.Events {
		if ev.Type == "response" {
			got = &model.Response{}
			json.Unmarshal(ev.Body, got)
		}
	}
	if got == nil || got.ID != rid || got.By != principal || got.Device != phone.device {
		t.Fatalf("agent changes: %+v", ch.Events)
	}
	var pol struct{ Policies []map[string]any }
	e.do("GET", "/agent/v1/policies?topic=server/audit", agentTok, nil, &pol)
	if len(pol.Policies) != 1 || pol.Policies[0]["text"] != "Always restart it above 90%" {
		t.Fatalf("policies %+v", pol)
	}
	var resolved AskView
	if code := e.do("POST", "/agent/v1/asks/"+q.ID+"/events", agentTok, map[string]any{"id": ids.NewULID(), "type": "resolve", "response": rid, "text": "Restarted at 10:02; memory 41%"}, &resolved); code != 201 || resolved.State != "resolved" {
		t.Fatalf("resolve %d %s", code, resolved.State)
	}
	var ch2 struct {
		Cursor string      `json:"cursor"`
		Events []*eventRow `json:"events"`
	}
	e.do("GET", "/agent/v1/changes?since="+ch.Cursor, agentTok, nil, &ch2)
	if len(ch2.Events) != 1 || ch2.Events[0].Type != "resolved" {
		t.Fatalf("cursor: %+v", ch2.Events)
	}
	for len(e.pushes) > 0 {
		<-e.pushes
	}
}

func TestApprovalNeedsDeviceSignature(t *testing.T) {
	e := newEnv(t)
	tok := e.agent("otto.accounting@fernhill.example", "Otto (accounting)")
	phone := e.signIn("iPhone")
	phone.enroll()

	ask := model.Ask{HILP: model.Version, ID: ids.NewULID(), Agent: "otto.accounting@fernhill.example", Principal: principal, Topic: "accounting/audit",
		Kind: "approval", Mode: "live", Title: "Book the Fernhill year-end close for FY2026?",
		Recommendation: &model.Recommendation{Option: "approve", Reason: "Matches the audit report"},
		Answer:         &model.AnswerSpec{Type: "choice", Options: []model.Option{{ID: "approve", Label: "Approve"}, {ID: "change", Label: "Change", Text: "required"}}},
		Action:         &model.Action{Type: "erpnext.period-close", Params: json.RawMessage(`{"company":"Fernhill","year":"FY2026","net":"-16350.00 ZAR"}`)},
		Expires:        e.clk.Now().Add(12 * time.Hour)}
	ask.Action.Digest = "sha-256=wrong"
	if code := e.do("PUT", "/agent/v1/asks/"+ask.ID, tok, ask, nil); code != 422 {
		t.Fatalf("wrong digest accepted %d", code)
	}
	ask.Action.Digest, _ = model.ActionDigest("live", ask.Action)
	var v AskView
	if code := e.do("PUT", "/agent/v1/asks/"+ask.ID, tok, ask, &v); code != 201 || v.Assurance != "A2" {
		t.Fatalf("create approval %d %+v", code, v)
	}

	r := model.Response{ID: ids.NewULID(), Ask: ask.ID, Outcome: "answered", Value: json.RawMessage(`{"option":"approve"}`), At: e.clk.Now().UTC().Truncate(time.Second)}
	if code := e.do("PUT", "/client/v1/asks/"+ask.ID+"/responses/"+r.ID, phone.token, r, nil); code != 422 {
		t.Fatalf("unsigned approval accepted: %d", code)
	}
	// Signed over the wrong value: refused.
	wrong := r
	wrong.Value = json.RawMessage(`{"option":"change","text":"x"}`)
	msg, _ := model.SigningPayload(principal, &ask, &wrong)
	r.Proof = &model.Proof{Type: "device-key", KeyID: phone.kid, Signature: crypto.SignES256(phone.key, msg)}
	if code := e.do("PUT", "/client/v1/asks/"+ask.ID+"/responses/"+r.ID, phone.token, r, nil); code != 422 {
		t.Fatalf("mis-signed approval accepted: %d", code)
	}
	msg, _ = model.SigningPayload(principal, &ask, &r)
	r.Proof.Signature = crypto.SignES256(phone.key, msg)
	var out AskView
	if code := e.do("PUT", "/client/v1/asks/"+ask.ID+"/responses/"+r.ID, phone.token, r, &out); code != 201 || out.Responses[0].Assurance != "A2" {
		t.Fatalf("signed approval: %d %+v", code, out)
	}

	// The agent verifies the signature itself against the published key.
	var keys struct {
		Keys []struct {
			KeyID string     `json:"key_id"`
			JWK   crypto.JWK `json:"jwk"`
		} `json:"keys"`
	}
	e.do("GET", "/agent/v1/principals/"+principal+"/keys", tok, nil, &keys)
	var full AskView
	e.do("GET", "/agent/v1/asks/"+ask.ID, tok, nil, &full)
	resp := full.Responses[0]
	if len(keys.Keys) != 1 || keys.Keys[0].KeyID != resp.Proof.KeyID {
		t.Fatalf("keys %+v", keys)
	}
	pub, _ := crypto.ParseJWK(keys.Keys[0].JWK)
	recomputed, _ := model.ActionDigest("live", ask.Action)
	if recomputed != full.Action.Digest {
		t.Fatal("digest")
	}
	payload, _ := model.SigningPayload(principal, &full.Ask, &resp)
	if !crypto.VerifyES256(pub, payload, resp.Proof.Signature) {
		t.Fatal("agent could not verify the approval")
	}
}

func TestQuietHoursHoldAndRelease(t *testing.T) {
	e := newEnv(t)
	tok := e.agent("otto.home@fernhill.example", "Otto (home)")
	phone := e.signIn("iPhone")
	phone.enroll()
	e.do("PUT", "/client/v1/pushers", phone.token, map[string]any{"kind": "gateway", "app_id": "a", "pushkey": "k", "url": e.gw.URL}, nil)
	c0 := phone.sync("")

	sast := time.FixedZone("SAST", 2*3600)
	e.clk.Set(time.Date(2026, 12, 9, 2, 30, 0, 0, sast))
	q := e.question("otto.home@fernhill.example")
	var v AskView
	e.do("PUT", "/agent/v1/asks/"+q.ID, tok, q, &v)
	if v.State != "held" {
		t.Fatalf("want held at 02:30, got %s", v.State)
	}
	e.noPush(t)
	phone.refreshTokens() // the access token from 10:00 the day before has expired
	if s := phone.sync(c0.Cursor); len(s.Asks) != 0 {
		t.Fatal("held Ask visible to the app")
	}
	// A critical alert breaks through.
	alert := model.Ask{HILP: model.Version, ID: ids.NewULID(), Agent: "otto.home@fernhill.example", Principal: principal, Kind: "alert", Mode: "live",
		Title: "Water leak under the kitchen sink", Urgency: "critical", Expires: e.clk.Now().Add(time.Hour)}
	e.do("PUT", "/agent/v1/asks/"+alert.ID, tok, alert, &v)
	if v.State != "delivered" {
		t.Fatalf("critical alert: %s", v.State)
	}
	if n := e.nextPush(t); n.Notification.Urgency != "critical" {
		t.Fatalf("%+v", n)
	}
	e.clk.Set(time.Date(2026, 12, 9, 7, 0, 30, 0, sast))
	if err := e.srv.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.findPush(t, func(n GatewayNotification) bool { return n.Notification.Ask == q.ID && n.Notification.Event == "ask" })
	var after AskView
	e.do("GET", "/agent/v1/asks/"+q.ID, tok, nil, &after)
	if after.State != "delivered" {
		t.Fatalf("after 07:00: %s", after.State)
	}

	// A reminder a day later, then expiry.
	e.clk.Add(25 * time.Hour)
	e.srv.Tick(context.Background())
	e.findPush(t, func(n GatewayNotification) bool {
		return n.Notification.Ask == q.ID && n.Notification.Event == "reminder"
	})
	e.clk.Add(48 * time.Hour)
	e.srv.Tick(context.Background())
	e.do("GET", "/agent/v1/asks/"+q.ID, tok, nil, &after)
	if after.State != "expired" {
		t.Fatalf("expiry: %s", after.State)
	}
}

func TestSecondDeviceNeedsVerification(t *testing.T) {
	e := newEnv(t)
	phone := e.signIn("iPhone")
	phone.enroll()
	tablet := e.signIn("iPad")
	if d := tablet.enroll(); d["status"] != "pending" {
		t.Fatalf("second device: %v", d)
	}
	if code := e.do("GET", "/client/v1/sync", tablet.token, nil, nil); code != 403 {
		t.Fatalf("pending device synced: %d", code)
	}
	msg, _ := model.DevicePayload("hilp.device.verify", principal, tablet.device, tablet.kid)
	if code := e.do("POST", "/client/v1/devices/"+tablet.device+"/verify", phone.token, map[string]any{"signature": crypto.SignES256(phone.key, msg)}, nil); code != 204 {
		t.Fatalf("verify %d", code)
	}
	if code := e.do("GET", "/client/v1/sync", tablet.token, nil, nil); code != 200 {
		t.Fatalf("verified device: %d", code)
	}
	// Revoking the tablet ends its session.
	if code := e.do("DELETE", "/client/v1/devices/"+tablet.device, phone.token, nil, nil); code != 204 {
		t.Fatal("revoke")
	}
	if code := e.do("GET", "/client/v1/me", tablet.token, nil, nil); code != 401 {
		t.Fatalf("revoked device still signed in: %d", code)
	}
	// Refresh tokens rotate, and a reused one signs the device out.
	resp, _ := http.PostForm(e.ts.URL+"/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {phone.refresh}, "client_id": {e.clientID()}})
	var tok map[string]any
	json.NewDecoder(resp.Body).Decode(&tok)
	resp.Body.Close()
	if resp.StatusCode != 200 || tok["access_token"] == nil {
		t.Fatalf("refresh %d %v", resp.StatusCode, tok)
	}
	resp, _ = http.PostForm(e.ts.URL+"/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {phone.refresh}, "client_id": {e.clientID()}})
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatal("reused refresh token accepted")
	}
	if code := e.do("GET", "/client/v1/me", tok["access_token"].(string), nil, nil); code != 401 {
		t.Fatalf("session should end after reuse: %d", code)
	}
}

func TestDedupeAcrossAgents(t *testing.T) {
	e := newEnv(t)
	t1 := e.agent("otto.accounting@fernhill.example", "Otto (accounting)")
	t2 := e.agent("otto.property@fernhill.example", "Otto (property)")
	phone := e.signIn("iPhone")
	phone.enroll()
	req := func(agent string) model.Ask {
		a := model.Ask{HILP: model.Version, ID: ids.NewULID(), Agent: agent, Principal: principal, Kind: "request", Mode: "live",
			Title: "Upload the November Main account statements", Dedupe: "bank/2026-11", Expires: e.clk.Now().Add(72 * time.Hour)}
		return a
	}
	a1, a2 := req("otto.accounting@fernhill.example"), req("otto.property@fernhill.example")
	e.do("PUT", "/agent/v1/asks/"+a1.ID, t1, a1, nil)
	var v2 AskView
	e.do("PUT", "/agent/v1/asks/"+a2.ID, t2, a2, &v2)
	if v2.MergedInto != a1.ID {
		t.Fatalf("not merged: %+v", v2)
	}
	s := phone.sync("")
	if len(s.Asks) != 1 || len(s.Asks[0].AlsoFor) != 1 || s.Asks[0].AlsoFor[0].ID != "otto.property@fernhill.example" {
		t.Fatalf("one card for both agents: %+v", s.Asks)
	}
	rid := ids.NewULID()
	e.do("PUT", "/client/v1/asks/"+a1.ID+"/responses/"+rid, phone.token, map[string]any{"outcome": "answered", "value": map[string]any{"done": true}, "at": e.clk.Now()}, nil)
	var got AskView
	e.do("GET", "/agent/v1/asks/"+a2.ID, t2, nil, &got)
	if got.State != "answered" || len(got.Responses) != 1 || got.Responses[0].ID != rid {
		t.Fatalf("second agent did not get the answer: %+v", got)
	}
	// The request is closed by the agent's own check, with the response id.
	var res AskView
	if code := e.do("POST", "/agent/v1/asks/"+a2.ID+"/events", t2, map[string]any{"id": ids.NewULID(), "type": "resolve", "response": rid, "text": "Statements found in SharePoint"}, &res); code != 201 {
		t.Fatalf("resolve merged: %d", code)
	}
}

func TestFollowUpAndLongPoll(t *testing.T) {
	e := newEnv(t)
	tok := e.agent("otto.property@fernhill.example", "Otto (property)")
	phone := e.signIn("iPhone")
	phone.enroll()
	c := phone.sync("")
	q := e.question("otto.property@fernhill.example")
	done := make(chan syncResp)
	go func() {
		var s syncResp
		e.do("GET", "/client/v1/sync?timeout=10&since="+c.Cursor, phone.token, nil, &s)
		done <- s
	}()
	time.Sleep(200 * time.Millisecond)
	start := time.Now()
	e.do("PUT", "/agent/v1/asks/"+q.ID, tok, q, nil)
	s := <-done
	if len(s.Asks) != 1 || time.Since(start) > 3*time.Second {
		t.Fatalf("long poll: %+v", s)
	}
	r1 := ids.NewULID()
	e.do("PUT", "/client/v1/asks/"+q.ID+"/responses/"+r1, phone.token, map[string]any{"outcome": "question", "value": map[string]any{"text": "How long would it be down?"}, "at": e.clk.Now()}, nil)
	fid := ids.NewULID()
	var v AskView
	code := e.do("POST", "/agent/v1/asks/"+q.ID+"/events", tok, map[string]any{"id": fid, "type": "follow_up", "title": "About 5 seconds. Restart it?",
		"answer": map[string]any{"type": "confirm"}, "recommendation": map[string]any{"value": map[string]any{"confirm": true}, "reason": "Short outage"}}, &v)
	if code != 201 || v.State != "input_required" || v.FollowUp.ID != fid {
		t.Fatalf("follow-up %d %+v", code, v)
	}
	if code := e.do("PUT", "/client/v1/asks/"+q.ID+"/responses/"+ids.NewULID(), phone.token, map[string]any{"outcome": "answered", "value": map[string]any{"confirm": true}, "at": e.clk.Now()}, nil); code != 422 {
		t.Fatalf("answer without follow_up id accepted: %d", code)
	}
	if code := e.do("PUT", "/client/v1/asks/"+q.ID+"/responses/"+ids.NewULID(), phone.token, map[string]any{"follow_up": fid, "outcome": "answered", "value": map[string]any{"confirm": true}, "at": e.clk.Now()}, &v); code != 201 || v.State != "answered" {
		t.Fatalf("follow-up answer %d", code)
	}
}

func TestLimitsAndAccess(t *testing.T) {
	e := newEnv(t)
	tok := e.agent("otto.quant@fernhill.example", "Otto (quant)")
	stranger, _ := e.admin.AddAgent(context.Background(), "spam@example.com", "Spam", "")
	q := e.question("spam@example.com")
	if code := e.do("PUT", "/agent/v1/asks/"+q.ID, stranger, q, nil); code != 403 {
		t.Fatalf("unallowed agent: %d", code)
	}
	q = e.question("otto.server@fernhill.example")
	if code := e.do("PUT", "/agent/v1/asks/"+q.ID, tok, q, nil); code != 403 {
		t.Fatalf("impersonation: %d", code)
	}
	for i := 0; i < 10; i++ {
		q := e.question("otto.quant@fernhill.example")
		if code := e.do("PUT", "/agent/v1/asks/"+q.ID, tok, q, nil); code != 201 {
			t.Fatalf("ask %d: %d", i, code)
		}
	}
	q = e.question("otto.quant@fernhill.example")
	if code := e.do("PUT", "/agent/v1/asks/"+q.ID, tok, q, nil); code != 429 {
		t.Fatalf("daily limit: %d", code)
	}
	req, _ := http.NewRequest("GET", e.ts.URL+"/agent/v1/me", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, _ := http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("missing HILP-Version: %d", resp.StatusCode)
	}
	// Disabling an agent withdraws its open Asks.
	n, err := e.admin.DisableAgent(context.Background(), "otto.quant@fernhill.example")
	if err != nil || n != 10 {
		t.Fatalf("disable: %d %v", n, err)
	}
	if code := e.do("GET", "/agent/v1/me", tok, nil, nil); code != 401 {
		t.Fatalf("disabled agent: %d", code)
	}
	_ = fmt.Sprint
}
