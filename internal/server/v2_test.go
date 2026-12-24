package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jld2015/wavio/internal/ids"
	"github.com/jld2015/wavio/internal/model"
	"github.com/jld2015/wavio/internal/webauthn"
)

type obj = map[string]any

// call2 sends a request in HILP 2.0 and returns the status and the reply.
func (e *env) call2(method, path, token string, body any) (int, obj) {
	e.t.Helper()
	var rd io.Reader
	if b, ok := body.([]byte); ok {
		rd = bytes.NewReader(b)
	} else if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.ts.URL+path, rd)
	req.Header.Set("HILP-Version", model.Version2)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	if v := resp.Header.Get("HILP-Version"); v != model.Version2 && !strings.Contains(path, "/receipts/") {
		e.t.Fatalf("%s %s: HILP-Version %q", method, path, v)
	}
	out := obj{}
	b, _ := io.ReadAll(resp.Body)
	if len(b) > 0 {
		if err := json.Unmarshal(b, &out); err != nil {
			e.t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, b)
		}
	}
	return resp.StatusCode, out
}

// want2 is call2 that insists on a status and, for a refusal, a code.
func (e *env) want2(status int, code, method, path, token string, body any) obj {
	e.t.Helper()
	got, out := e.call2(method, path, token, body)
	if got != status || (code != "" && out["code"] != code) {
		b, _ := json.Marshal(out)
		e.t.Fatalf("%s %s: got %d, want %d %s: %s", method, path, got, status, code, b)
	}
	return out
}

func (e *env) event2(status int, code, token string, ask any, body obj) obj {
	e.t.Helper()
	if body["id"] == nil {
		body["id"] = ids.NewULID()
	}
	return e.want2(status, code, "POST", "/agent/v1/asks/"+ask.(string)+"/events", token, body)
}

// phone2 is the person's first device, with an active passkey and a push
// gateway to see the pushes by.
func (e *env) phone2() (*app, *webauthn.SoftAuthenticator) {
	e.t.Helper()
	phone := e.signInPWA("iPhone")
	key := webauthn.NewSoftAuthenticator(e.srv.rp())
	phone.registerPasskey(key)
	if code := e.do("PUT", "/client/v1/pushers", phone.token, obj{"kind": "gateway", "app_id": "test", "pushkey": "k", "url": e.gw.URL + "/_hilp/push/v1/notify"}, nil); code != 200 {
		e.t.Fatal("pusher", code)
	}
	return phone, key
}

func (e *env) respond2(status int, code string, a *app, ask any, body obj) obj {
	e.t.Helper()
	rid, _ := body["id"].(string)
	if rid == "" {
		rid = ids.NewULID()
	}
	delete(body, "id")
	if body["at"] == nil {
		body["at"] = e.clk.Now().UTC().Format(time.RFC3339)
	}
	return e.want2(status, code, "PUT", "/client/v1/asks/"+ask.(string)+"/responses/"+rid, a.token, body)
}

// approve signs an approval the way an app does: from the Ask view as it came.
func (e *env) approve(a *app, key *webauthn.SoftAuthenticator, ask any, mutate func(signed obj)) obj {
	e.t.Helper()
	v := e.want2(200, "", "GET", "/client/v1/asks/"+ask.(string), a.token, nil)
	rid, at := ids.NewULID(), e.clk.Now().UTC().Format(time.RFC3339)
	var follow any
	if f, ok := v["follow_up"].(map[string]any); ok {
		follow = obj{"detail": f["detail"], "facts": f["facts"]}
	}
	signed := obj{"format": "hilp-approval-1", "ask": v["id"], "revision": v["revision"], "agent": v["agent"], "principal": v["principal"], "mode": v["mode"],
		"expires": v["expires"], "shown": obj{"title": v["title"], "detail": v["detail"], "facts": v["facts"], "recommendation": v["recommendation"], "follow_up": follow},
		"action": v["action"], "response": rid, "outcome": "approved", "at": at}
	if mutate != nil {
		mutate(signed)
	}
	b, _ := json.MarshalIndent(signed, "", " ") // the exact bytes count, whatever their layout
	as := key.Get(webauthn.Challenge(b))
	out := obj{"id": rid, "outcome": "approved", "revision": v["revision"], "at": at, "signed": base64.RawURLEncoding.EncodeToString(b),
		"proof": obj{"type": "webauthn", "credential_id": as.CredentialID, "client_data_json": as.ClientDataJSON, "authenticator_data": as.AuthenticatorData, "signature": as.Signature}}
	if r, ok := v["response"].(map[string]any); ok && v["state"] == "answered" {
		out["replaces"] = r["id"]
	}
	return out
}

const otto = "otto.finance@fernhill.example"

func payment(e *env) obj {
	return obj{"key": "payments/INV-0931", "kind": "approval", "mode": "live", "topic": "finance/payments", "title": "Pay Northgrid Energy $18,420.55 for November?",
		"facts": []obj{{"text": "The invoice matches the meter readings", "source": "Invoice INV-0931", "at": "2026-12-08T03:41:00+02:00"},
			{"text": "The supplier wrote:", "quote": "Please settle <by the 15th> & soon", "untrusted": true}},
		"recommendation": obj{"outcome": "approved", "reason": "Complete, and due on the 15th"},
		"action":         obj{"type": "bank.payment", "params": obj{"to": "Northgrid Energy", "amount": "18420.55 USD", "n": 1.0}},
		"expires":        e.clk.Now().Add(30 * time.Hour).Format(time.RFC3339)}
}

func TestV2SmallestAsk(t *testing.T) {
	e := newEnv(t)
	tok := e.agent(otto, "Otto (finance)")
	phone, _ := e.phone2()

	q := obj{"key": "server/update-day", "title": "Which day suits you for the server update?"}
	a := e.want2(201, "", "POST", "/agent/v1/asks", tok, q)
	if a["kind"] != "question" || a["answer"].(map[string]any)["type"] != "text" || a["state"] != "delivered" || a["revision"] != 1.0 || a["made_under"] != model.Version2 {
		t.Fatalf("%v", a)
	}
	if n := e.nextPush(t); n.Notification.Event != "ask" || n.Notification.Ask != a["id"] {
		t.Fatalf("%+v", n)
	}
	// Again: the same card, and no second push.
	b := e.want2(200, "", "POST", "/agent/v1/asks", tok, q)
	if b["id"] != a["id"] || b["differs"] != false {
		t.Fatalf("%v", b)
	}
	q["title"] = "Which day is best?"
	if b = e.want2(200, "", "POST", "/agent/v1/asks", tok, q); b["differs"] != true || b["title"] != a["title"] {
		t.Fatalf("%v", b)
	}
	e.noPush(t)

	// A 2027-01 app doesn't see it, and neither does a 2027-01 program.
	if s := phone.sync(""); len(s.Asks) != 0 {
		t.Fatal("a 2027-01 app was sent a 2.0 Ask")
	}
	if code := e.do("GET", "/agent/v1/asks/"+a["id"].(string), tok, nil, nil); code != 404 {
		t.Fatal(code)
	}
	var ch struct{ Events []obj }
	e.do("GET", "/agent/v1/changes", tok, nil, &ch)
	if len(ch.Events) != 0 {
		t.Fatalf("%v", ch.Events)
	}

	// The answer, sent twice as the same bytes.
	r := obj{"id": ids.NewULID(), "outcome": "answered", "revision": 1, "value": obj{"text": "Sunday"}, "note": "after 9"}
	r2 := obj{}
	for k, v := range r {
		r2[k] = v
	}
	if v := e.respond2(201, "", phone, a["id"], r); v["state"] != "answered" {
		t.Fatalf("%v", v)
	}
	e.respond2(200, "", phone, a["id"], r2)
	e.respond2(422, "idempotency_mismatch", phone, a["id"], obj{"id": e.latest(tok, a["id"])["id"], "outcome": "declined", "revision": 1})
	e.respond2(409, "already_answered", phone, a["id"], obj{"outcome": "declined", "revision": 1})

	// It is waiting for the agent, and the key says so.
	c := e.want2(409, "answered", "POST", "/agent/v1/asks", tok, q)
	if c["response"].(map[string]any)["note"] != "after 9" || c["ask"].(map[string]any)["id"] != a["id"] {
		t.Fatalf("%v", c)
	}
	list := e.want2(200, "", "GET", "/agent/v1/asks?state=open", tok, nil)["asks"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["response"].(map[string]any)["value"].(map[string]any)["text"] != "Sunday" {
		t.Fatalf("%v", list)
	}
	rid := c["response"].(map[string]any)["id"]
	use := obj{"id": ids.NewULID(), "type": "use", "response": rid}
	e.event2(201, "", tok, a["id"], use)
	if u := e.event2(200, "", tok, a["id"], use); u["replayed"] != true {
		t.Fatalf("%v", u)
	}
	e.event2(409, "used", tok, a["id"], obj{"type": "use", "response": rid})
	e.event2(409, "used", tok, a["id"], obj{"type": "withdraw", "reason": "x"})
	e.event2(409, "used", tok, a["id"], obj{"type": "follow_up", "title": "x"})
	e.event2(422, "invalid", tok, a["id"], obj{"type": "resolve"})
	e.event2(201, "", tok, a["id"], obj{"type": "resolve", "response": rid, "text": "Booked for Sunday"})
	e.event2(409, "closed", tok, a["id"], obj{"type": "resolve", "text": "again"})

	// Asked again: a new card that knows how the last one ended.
	d := e.want2(201, "", "POST", "/agent/v1/asks", tok, q)
	p := d["previous"].(map[string]any)
	if d["id"] == a["id"] || p["closed_as"] != "resolved" || p["outcome"] != "answered" || p["note"] != "after 9" || p["always"] != nil {
		t.Fatalf("%v", p)
	}
}

func (e *env) latest(tok string, ask any) obj {
	e.t.Helper()
	r, _ := e.want2(200, "", "GET", "/agent/v1/asks/"+ask.(string), tok, nil)["response"].(map[string]any)
	return r
}

func TestV2Approval(t *testing.T) {
	e := newEnv(t)
	tok := e.agent(otto, "Otto (finance)")
	phone, key := e.phone2()
	a := e.want2(201, "", "POST", "/agent/v1/asks", tok, payment(e))
	id := a["id"]
	action := payment(e)["action"]

	// Every way a yes can be wrong.
	e.respond2(422, "signature_required", phone, id, obj{"outcome": "approved", "revision": 1})
	e.respond2(422, "invalid", phone, id, obj{"outcome": "answered", "revision": 1, "value": obj{"text": "ok"}})
	withNote := e.approve(phone, key, id, nil)
	withNote["note"] = "but from the other account"
	e.respond2(422, "invalid", phone, id, withNote)
	for name, m := range map[string]func(obj){
		"title":    func(s obj) { s["shown"].(obj)["title"] = "Something else" },
		"action":   func(s obj) { s["action"] = obj{"type": "bank.payment", "params": obj{"to": "Mallory"}} },
		"revision": func(s obj) { s["revision"] = 2 },
		"extra":    func(s obj) { s["extra"] = true },
		"missing":  func(s obj) { delete(s["shown"].(obj), "detail") },
		"empty":    func(s obj) { s["shown"].(obj)["detail"] = "" },
		"format":   func(s obj) { s["format"] = "hilp-approval-2" },
		"response": func(s obj) { s["response"] = ids.NewULID() },
	} {
		if out := e.respond2(422, "bad_signature", phone, id, e.approve(phone, key, id, m)); out == nil {
			t.Fatal(name)
		}
	}
	stranger := webauthn.NewSoftAuthenticator(e.srv.rp())
	e.respond2(422, "bad_signature", phone, id, e.approve(phone, stranger, id, nil))

	// Yes, no, and yes again: the latest counts, and names what it replaces.
	e.event2(409, "wrong_state", tok, id, obj{"type": "use", "response": ids.NewULID(), "action": action})
	yes := e.approve(phone, key, id, nil)
	yesID := yes["id"]
	e.respond2(201, "", phone, id, yes)
	e.event2(409, "wrong_state", tok, id, obj{"type": "use", "response": ids.NewULID(), "action": action})
	e.respond2(409, "already_answered", phone, id, obj{"outcome": "other", "revision": 1, "note": "wait"})
	e.respond2(201, "", phone, id, obj{"outcome": "declined", "revision": 1})
	e.event2(409, "wrong_state", tok, id, obj{"type": "use", "response": yesID, "action": action})
	e.event2(409, "wrong_state", tok, id, obj{"type": "use", "response": e.latest(tok, id)["id"], "action": action})
	e.event2(409, "wrong_state", tok, id, obj{"type": "follow_up", "detail": "please"})
	yes = e.approve(phone, key, id, nil)
	yesID = yes["id"]
	e.respond2(201, "", phone, id, yes)

	// Only the signed action, and only once.
	e.event2(422, "invalid", tok, id, obj{"type": "use", "response": yesID})
	e.event2(422, "invalid", tok, id, obj{"type": "use", "response": yesID, "action": obj{"type": "bank.payment", "params": obj{"to": "Mallory"}}})
	e.event2(409, "not_used", tok, id, obj{"type": "resolve", "text": "Paid"})
	e.want2(409, "answered", "POST", "/agent/v1/asks", tok, payment(e))
	use := e.event2(201, "", tok, id, obj{"type": "use", "response": yesID, "action": obj{"params": obj{"amount": "18420.55 USD", "n": 1, "to": "Northgrid Energy"}, "type": "bank.payment"}})
	if use["used"] == nil || use["replayed"] != nil {
		t.Fatalf("%v", use)
	}
	e.event2(409, "used", tok, id, obj{"type": "use", "response": yesID, "action": action})
	e.respond2(409, "used", phone, id, obj{"outcome": "declined", "revision": 1})
	repl := payment(e)
	repl["replaces"], repl["response"] = id, yesID
	e.want2(409, "used", "POST", "/agent/v1/asks", tok, repl)
	e.event2(201, "", tok, id, obj{"type": "resolve", "response": yesID, "result": "partly_done", "text": "The bank asked for a second code"})
	// An approval that did not become done is told to the person.
	e.findPush(t, func(n GatewayNotification) bool { return n.Notification.Event == "closed" })
}

func TestV2ApprovalFollowUpAndRevoke(t *testing.T) {
	e := newEnv(t)
	tok := e.agent(otto, "Otto (finance)")
	phone, key := e.phone2()
	id := e.want2(201, "", "POST", "/agent/v1/asks", tok, payment(e))["id"]
	action := payment(e)["action"]
	yes := e.approve(phone, key, id, nil)
	yesID := yes["id"]
	e.respond2(201, "", phone, id, yes)

	// More detail opens the decision again and cancels the yes.
	e.event2(422, "invalid", tok, id, obj{"type": "follow_up", "title": "Now?"})
	f := e.event2(201, "", tok, id, obj{"type": "follow_up", "detail": "The bank changed the fee", "facts": []obj{{"text": "Fee: $4", "sensitive": true}}})
	if f["state"] != "input_required" || f["revision"] != 2.0 {
		t.Fatalf("%v", f)
	}
	e.event2(409, "wrong_state", tok, id, obj{"type": "use", "response": yesID, "action": action})
	stale := e.approve(phone, key, id, nil)
	stale["revision"] = 1
	e.respond2(409, "changed", phone, id, stale)
	yes = e.approve(phone, key, id, nil)
	yesID = yes["id"]
	e.respond2(201, "", phone, id, yes)

	// A passkey that is revoked takes its unused approvals with it.
	if code, _ := e.call2("DELETE", "/client/v1/passkeys/"+key.ID(), phone.token, nil); code != 204 {
		t.Fatal(code)
	}
	e.event2(422, "bad_signature", tok, id, obj{"type": "use", "response": yesID, "action": action})
	if e.latest(tok, id)["signed"] == nil {
		t.Fatal("the agent can't check the approval itself")
	}
	keys := e.want2(200, "", "GET", "/agent/v1/principals/"+principal+"/keys", tok, nil)["keys"].([]any)
	if k := keys[0].(map[string]any); k["status"] != "revoked" || k["revoked"] == nil {
		t.Fatalf("%v", k)
	}

	// Nobody used it: it expires, and the person is told once.
	e.clk.Add(31 * time.Hour)
	for e.srv.Tick(context.Background()); len(e.pushes) > 0; <-e.pushes {
	}
	if v := e.want2(200, "", "GET", "/agent/v1/asks/"+id.(string), tok, nil); v["state"] != "expired" {
		t.Fatalf("%v", v["state"])
	}
}

func TestV2UnusedAndTestMode(t *testing.T) {
	e := newEnv(t)
	tok := e.agent(otto, "Otto (finance)")
	phone, key := e.phone2()
	id := e.want2(201, "", "POST", "/agent/v1/asks", tok, payment(e))["id"]
	e.respond2(201, "", phone, id, e.approve(phone, key, id, nil))
	e.clk.Add(30*time.Hour + time.Minute) // 16:01
	e.srv.Tick(context.Background())
	e.findPush(t, func(n GatewayNotification) bool { return n.Notification.Event == "unused" && n.Notification.Ask == id })

	phone.refreshTokens()
	p := payment(e)
	p["mode"] = "test"
	id = e.want2(201, "", "POST", "/agent/v1/asks", tok, p)["id"]
	yes := e.approve(phone, key, id, nil)
	yesID := yes["id"]
	e.respond2(201, "", phone, id, yes)
	e.event2(409, "wrong_state", tok, id, obj{"type": "use", "response": yesID, "action": p["action"]})
	delete(p, "mode")
	e.want2(422, "invalid", "POST", "/agent/v1/asks", tok, p)
	p["mode"], p["title"] = "live", strings.Repeat("x", 100)
	p["detail"] = strings.Repeat("é", 20000)
	p["ext"] = obj{"com.example.big": strings.Repeat("x", 40000)}
	e.want2(413, "too_large", "POST", "/agent/v1/asks", tok, p)
	p = payment(e)
	p["action"] = obj{"type": "x", "params": obj{"account": json.Number("9007199254740993")}}
	e.want2(422, "invalid", "POST", "/agent/v1/asks", tok, p)
}

func TestV2Key(t *testing.T) {
	e := newEnv(t)
	tok := e.agent(otto, "Otto (finance)")
	phone, _ := e.phone2()
	choice := func() obj {
		return obj{"key": "k", "title": "Restart?", "answer": obj{"type": "choice", "options": []obj{{"id": "yes", "label": "Yes"}, {"id": "no", "label": "No"}}},
			"recommendation": obj{"option": "yes", "reason": "It frees memory"}}
	}
	a := e.want2(201, "", "POST", "/agent/v1/asks", tok, choice())
	other := choice()
	other["answer"] = obj{"type": "text"}
	delete(other, "recommendation")
	e.want2(409, "key_in_use", "POST", "/agent/v1/asks", tok, other)
	e.want2(409, "key_in_use", "POST", "/agent/v1/asks", tok, payment2(e, "k"))
	inTest := choice()
	inTest["mode"] = "test"
	e.want2(201, "", "POST", "/agent/v1/asks", tok, inTest)

	// Later, then more urgent: it comes back now, with the new text.
	e.respond2(201, "", phone, a["id"], obj{"outcome": "deferred", "revision": 1, "until": e.clk.Now().Add(5 * time.Hour)})
	raised := choice()
	raised["urgency"], raised["title"] = "critical", "Restart now?"
	for len(e.pushes) > 0 {
		<-e.pushes
	}
	b := e.want2(200, "", "POST", "/agent/v1/asks", tok, raised)
	if b["id"] != a["id"] || b["title"] != "Restart now?" || b["urgency"] != "critical" || b["revision"] != 2.0 || b["deferred_until"] != nil {
		t.Fatalf("%v", b)
	}
	e.findPush(t, func(n GatewayNotification) bool {
		return n.Notification.Event == "ask" && n.Notification.Urgency == "critical"
	})
	e.respond2(409, "changed", phone, a["id"], obj{"outcome": "answered", "revision": 1, "value": obj{"option": "yes"}})
	e.respond2(201, "", phone, a["id"], obj{"outcome": "declined", "revision": 1})

	// Replacing it needs the answer it has.
	rid := e.latest(tok, a["id"])["id"]
	raised["replaces"] = a["id"]
	e.want2(409, "answered", "POST", "/agent/v1/asks", tok, raised)
	raised["response"] = rid
	c := e.want2(201, "", "POST", "/agent/v1/asks", tok, raised)
	if p := c["previous"].(map[string]any); p["closed_as"] != "replaced" || p["outcome"] != "declined" {
		t.Fatalf("%v", p)
	}
	if o := e.want2(200, "", "GET", "/agent/v1/asks/"+a["id"].(string), tok, nil); o["state"] != "withdrawn" || o["withdrawal"].(map[string]any)["superseded_by"] != c["id"] {
		t.Fatalf("%v", o)
	}
	// A closed one leaves nothing to replace: the key's own rules hold.
	if d := e.want2(200, "", "POST", "/agent/v1/asks", tok, raised); d["id"] != c["id"] {
		t.Fatalf("%v", d)
	}

	// A fire is news even if the smoke was read.
	n := e.want2(201, "", "POST", "/agent/v1/asks", tok, obj{"key": "disk", "kind": "notice", "title": "Disk at 80%"})
	e.respond2(201, "", phone, n["id"], obj{"outcome": "answered", "revision": 1, "always": "Tell me at 70%"})
	e.want2(409, "answered", "POST", "/agent/v1/asks", tok, obj{"key": "disk", "kind": "notice", "title": "Disk at 81%"})
	n2 := e.want2(201, "", "POST", "/agent/v1/asks", tok, obj{"key": "disk", "kind": "alert", "urgency": "critical", "title": "Disk full"})
	if n2["always"] != "Tell me at 70%" {
		t.Fatalf("the wish was lost: %v", n2)
	}
	e.event2(409, "wrong_state", tok, n2["id"], obj{"type": "withdraw"})

	// Answer types that agents use today.
	for _, kind := range []string{"request", "notice"} {
		q := choice()
		q["key"], q["kind"] = kind, kind
		delete(q, "recommendation")
		e.want2(201, "", "POST", "/agent/v1/asks", tok, q)
	}
}

func payment2(e *env, key string) obj {
	p := payment(e)
	p["key"] = key
	return p
}

func TestV2Always(t *testing.T) {
	e := newEnv(t)
	tok := e.agent(otto, "Otto (finance)")
	phone, _ := e.phone2()
	id := e.want2(201, "", "POST", "/agent/v1/asks", tok, obj{"key": "a", "topic": "server", "title": "Restart?"})["id"]
	e.respond2(201, "", phone, id, obj{"outcome": "other", "revision": 1, "note": "Yes", "always": "Always restart above 90%"})
	e.event2(409, "wrong_state", tok, id, obj{"type": "withdraw"})
	e.event2(422, "invalid", tok, id, obj{"type": "resolve", "text": "Restarted"})
	v := e.event2(201, "", tok, id, obj{"type": "resolve", "text": "Restarted", "rule": obj{"kept": true, "text": "Restart above 90% without asking"}})
	rule := v["resolution"].(map[string]any)["rule"].(map[string]any)
	if v["always"] != nil || rule["wish"] != "Always restart above 90%" || rule["kept"] != true {
		t.Fatalf("%v", v)
	}
	if p := e.want2(201, "", "POST", "/agent/v1/asks", tok, obj{"key": "a", "title": "Restart?"})["previous"].(map[string]any); p["always"] != "Always restart above 90%" {
		t.Fatalf("%v", p)
	}

	// No lasting yes on an approval, but a lasting no.
	pid := e.want2(201, "", "POST", "/agent/v1/asks", tok, payment(e))["id"]
	e.respond2(422, "invalid", phone, pid, obj{"outcome": "other", "revision": 1, "note": "ok", "always": "pay them always"})
	e.respond2(201, "", phone, pid, obj{"outcome": "declined", "revision": 1, "always": "Never pay them"})
	for len(e.pushes) > 0 {
		<-e.pushes
	}
	e.event2(201, "", tok, pid, obj{"type": "resolve", "result": "not_done", "text": "Not paid", "rule": obj{"kept": false, "text": "I can't change my instructions"}})
	e.findPush(t, func(n GatewayNotification) bool { return n.Notification.Event == "rule_not_kept" })
	// Test Asks take nothing that lasts.
	id = e.want2(201, "", "POST", "/agent/v1/asks", tok, obj{"key": "t", "mode": "test", "title": "Restart?"})["id"]
	e.respond2(422, "invalid", phone, id, obj{"outcome": "declined", "revision": 1, "always": "never"})
}

func TestV2Tasks(t *testing.T) {
	e := newEnv(t)
	tok := e.agent(otto, "Otto (finance)")
	old := e.agent("old@fernhill.example", "Old")
	e.do("GET", "/agent/v1/me", old, nil, nil)
	phone, _ := e.phone2()
	task := func(agent, topic, always string) obj {
		o := obj{"agent": agent, "topic": topic, "title": "Find out why the bill is higher", "detail": nil}
		if always != "" {
			o["always"] = always
		}
		return o
	}
	path := func() string { return "/client/v1/tasks/" + ids.NewULID() }
	e.want2(409, "wrong_state", "PUT", path(), phone.token, task("old@fernhill.example", "finance", "x"))
	e.want2(200, "", "PUT", "/agent/v1/topics/finance/payments", tok, obj{"tasks": true})
	e.want2(422, "invalid", "PUT", path(), phone.token, task(otto, "finance", ""))
	ag := e.want2(200, "", "GET", "/client/v1/agents", phone.token, nil)["agents"].([]any)
	if x := ag[1].(map[string]any); x["id"] != otto || x["task_topics"].([]any)[0] != "finance/payments" || x["last_seen"] == nil || x["version"] != model.Version2 {
		t.Fatalf("%v", ag)
	}
	p := path()
	a := e.want2(201, "", "PUT", p, phone.token, task(otto, "finance/payments", ""))
	e.want2(200, "", "PUT", p, phone.token, task(otto, "finance/payments", ""))
	if a["state"] != "answered" || a["kind"] != "task" || a["expires"] != nil || a["key"] != nil || a["response"] != nil {
		t.Fatalf("%v", a)
	}
	id := a["id"]
	if l := e.want2(200, "", "GET", "/agent/v1/asks?topic=finance", tok, nil)["asks"].([]any); len(l) != 1 {
		t.Fatalf("%v", l)
	}
	e.event2(409, "wrong_state", tok, id, obj{"type": "withdraw"})
	e.event2(201, "", tok, id, obj{"type": "follow_up", "title": "Which account?"})
	e.respond2(201, "", phone, id, obj{"outcome": "answered", "revision": 2, "value": obj{"text": "The main one"}})
	e.event2(422, "invalid", tok, id, obj{"type": "use"})
	e.event2(201, "", tok, id, obj{"type": "use", "response": e.latest(tok, id)["id"]})
	e.want2(409, "used", "DELETE", p, phone.token, nil)
	e.event2(201, "", tok, id, obj{"type": "resolve", "text": "It was a cold month"})

	// A rule may go to any allowed agent, in any topic; it can be cancelled.
	p = path()
	e.want2(201, "", "PUT", p, phone.token, task(otto, "", "Stop restarting it"))
	if code, _ := e.call2("DELETE", p, phone.token, nil); code != 204 {
		t.Fatal(code)
	}
	if code, _ := e.call2("DELETE", p, phone.token, nil); code != 204 {
		t.Fatal(code)
	}
}

func TestV2Attention(t *testing.T) {
	e := newEnv(t)
	tok := e.agent(otto, "Otto (finance)")
	phone, _ := e.phone2()
	ctx := context.Background()
	drain := func() (n int) {
		e.srv.WaitPushes()
		for len(e.pushes) > 0 {
			if p := <-e.pushes; p.Notification.Event == "ask" || p.Notification.Event == "reminder" {
				n++
			}
		}
		return
	}
	tick := func(d time.Duration) int { e.clk.Add(d); e.srv.Tick(ctx); return drain() }

	// Later: out of the count, back at its time, and answerable meanwhile.
	id := e.want2(201, "", "POST", "/agent/v1/asks", tok, obj{"key": "l", "title": "Which day?"})["id"]
	drain()
	e.respond2(422, "invalid", phone, id, obj{"outcome": "deferred", "revision": 1, "until": e.clk.Now().Add(400 * time.Hour)})
	v := e.respond2(201, "", phone, id, obj{"outcome": "deferred", "revision": 1, "until": e.clk.Now().Add(2 * time.Hour)})
	if v["state"] != "seen" || v["deferred_until"] == nil {
		t.Fatalf("%v", v)
	}
	s := e.want2(200, "", "GET", "/client/v1/sync", phone.token, nil)
	if s["counts"].(map[string]any)["open"] != 0.0 {
		t.Fatalf("%v", s["counts"])
	}
	if tick(time.Hour) != 0 || tick(61*time.Minute) != 1 || tick(time.Minute) != 0 {
		t.Fatal("Later did not come back once")
	}
	e.event2(201, "", tok, id, obj{"type": "withdraw", "reason": "done"})

	// Critical: 5, 15 and 30 minutes, then hourly, until somebody opens it.
	id = e.want2(201, "", "POST", "/agent/v1/asks", tok, obj{"key": "c", "kind": "alert", "urgency": "critical", "title": "Fire"})["id"]
	drain()
	got := []int{}
	for i := 0; i < 32; i++ { // every 5 minutes for 160 minutes
		got = append(got, tick(5*time.Minute+time.Second))
	}
	n := 0
	for _, x := range got {
		n += x
	}
	if got[0] != 1 || got[1] != 0 || got[2] != 1 || got[5] != 1 || n != 5 {
		t.Fatalf("repeats %v", got)
	}
	if code := e.health(); code != 503 {
		t.Fatal("healthz should fail while something critical is unseen", code)
	}
	phone.refreshTokens()
	e.want2(204, "", "POST", "/client/v1/asks/"+id.(string)+"/seen", phone.token, obj{})
	if e.health() != 200 || tick(3*time.Hour) != 0 {
		t.Fatal("still repeating after it was opened")
	}

	// Quiet hours: a critical one waits unless its agent may interrupt.
	phone.refreshTokens()
	e.want2(200, "", "PATCH", "/client/v1/agents/"+otto, phone.token, obj{"may_interrupt": false})
	e.clk.Set(time.Date(2026, 12, 9, 2, 0, 0, 0, e.clk.Now().Location()))
	a := e.want2(201, "", "POST", "/agent/v1/asks", tok, obj{"key": "q", "kind": "alert", "urgency": "critical", "title": "Fire"})
	if a["state"] != "held" || a["may_interrupt"] != false || tick(time.Minute) != 0 {
		t.Fatalf("%v", a)
	}
	phone.refreshTokens()
	e.want2(200, "", "PATCH", "/client/v1/agents/"+otto, phone.token, obj{"may_interrupt": true})
	if tick(time.Minute) != 1 {
		t.Fatal("a critical Ask did not break through")
	}
}

func (e *env) health() int {
	resp, err := http.Get(e.ts.URL + "/healthz")
	if err != nil {
		e.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestV2Receipt(t *testing.T) {
	e := newEnv(t)
	tok := e.agent(otto, "Otto (finance)")
	phone, _ := e.phone2()
	id := e.want2(201, "", "POST", "/agent/v1/asks", tok, obj{"key": "r", "title": "Which day?"})["id"].(string)
	rt, err := e.srv.receipt(context.Background(), phone.device, pushJob{event: "ask", ask: id})
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{204, 404} {
		resp, err := http.Post(e.ts.URL+"/client/v1/receipts/"+rt, "", nil)
		if err != nil || resp.StatusCode != want {
			t.Fatal(i, err, resp.StatusCode)
		}
	}
	if v := e.want2(200, "", "GET", "/agent/v1/asks/"+id, tok, nil); v["shown_at"] == nil {
		t.Fatal("not shown")
	}
	d := e.want2(200, "", "GET", "/client/v1/devices", phone.token, nil)["devices"].([]any)[0].(map[string]any)
	if d["last_shown"] == nil {
		t.Fatalf("%v", d)
	}
}

// An Ask made under 2027-01, answered in the 2.0 app, still reads as 2027-01
// to the agent that asked.
func TestV2AppAnswersLegacyAsks(t *testing.T) {
	e := newEnv(t)
	tok := e.agent("otto.server@fernhill.example", "Otto (servers)")
	phone, _ := e.phone2()
	ask := func() string {
		q := e.question("otto.server@fernhill.example")
		q.Answer.Options = q.Answer.Options[:2]
		if code := e.do("PUT", "/agent/v1/asks/"+q.ID, tok, q, nil); code != 201 {
			t.Fatal(code)
		}
		return q.ID
	}
	last := func(id string) (string, string, string) {
		var ch struct {
			Events []struct {
				Ask, Type, State string
				Body             struct {
					Outcome string
					Value   json.RawMessage
				}
			}
		}
		e.do("GET", "/agent/v1/changes", tok, nil, &ch)
		x := ch.Events[len(ch.Events)-1]
		if x.Ask != id || x.Type != "response" {
			t.Fatalf("%+v", x)
		}
		return x.Body.Outcome, string(x.Body.Value), x.State
	}
	id := ask()
	v := e.want2(200, "", "GET", "/client/v1/asks/"+id, phone.token, nil)
	if v["made_under"] != model.Version || v["revision"] != 1.0 {
		t.Fatalf("%v", v)
	}
	e.respond2(422, "invalid", phone, id, obj{"outcome": "answered", "revision": 1, "value": obj{"option": "yes"}, "always": "always"})
	e.respond2(201, "", phone, id, obj{"outcome": "answered", "revision": 1, "value": obj{"option": "yes"}, "note": "after 8"})
	if o, val, _ := last(id); o != "answered" || val != `{"option":"yes","text":"after 8"}` {
		t.Fatal(o, val)
	}
	// A 2.0 read of the same answer has the note apart, and 2.0 events work.
	if r := e.latest(tok, id); r["note"] != "after 8" || len(r["value"].(map[string]any)) != 1 {
		t.Fatalf("%v", r)
	}
	e.event2(201, "", tok, id, obj{"type": "use", "response": e.latest(tok, id)["id"]})
	e.event2(201, "", tok, id, obj{"type": "resolve", "text": "Restarted"})

	id = ask()
	e.respond2(201, "", phone, id, obj{"outcome": "other", "revision": 1, "note": "Ask Anna"})
	if o, val, _ := last(id); o != "answered" || val != `{"text":"Ask Anna"}` {
		t.Fatal(o, val)
	}
	if r := e.latest(tok, id); r["outcome"] != "other" || r["note"] != "Ask Anna" {
		t.Fatalf("%v", r)
	}
	id = ask()
	e.respond2(201, "", phone, id, obj{"outcome": "deferred", "revision": 1, "until": e.clk.Now().Add(time.Hour).UTC()})
	if o, _, st := last(id); o != "deferred" || st != "seen" {
		t.Fatal(o, st)
	}
	e.respond2(201, "", phone, id, obj{"outcome": "declined", "revision": 1})
	if o, _, st := last(id); o != "declined" || st != "answered" {
		t.Fatal(o, st)
	}
}

// An account whose only device signed out is not a new account: a password
// alone must not mint a passkey that approves (HILP 2.0 review, W-20).
func TestNoTrustOnSecondFirstDevice(t *testing.T) {
	e := newEnv(t)
	phone, _ := e.phone2()
	if code := e.do("DELETE", "/client/v1/devices/"+phone.device, phone.token, nil, nil); code != 204 {
		t.Fatal(code)
	}
	thief := e.signInPWA("Laptop")
	if d := thief.registerPasskey(webauthn.NewSoftAuthenticator(e.srv.rp())); d.Status != "pending" || d.Passkey.Status != "pending" {
		t.Fatalf("%+v", d)
	}
}

// More urgent news never disappears into an older card, and earlier updates
// survive later ones.
func TestLegacyFixes(t *testing.T) {
	e := newEnv(t)
	tok := e.agent("otto.server@fernhill.example", "Otto (servers)")
	tok2 := e.agent("otto.ops@fernhill.example", "Otto (ops)")
	e.phone2()
	q := e.question("otto.server@fernhill.example")
	q.Dedupe = "disk"
	e.do("PUT", "/agent/v1/asks/"+q.ID, tok, q, nil)
	e.nextPush(t)
	c := e.question("otto.ops@fernhill.example")
	c.Dedupe, c.Urgency = "disk", "critical"
	var v AskView
	e.do("PUT", "/agent/v1/asks/"+c.ID, tok2, c, &v)
	if v.MergedInto != "" {
		t.Fatal("a critical Ask was merged into a normal one")
	}
	if n := e.nextPush(t); n.Notification.Ask != c.ID || n.Notification.Urgency != "critical" {
		t.Fatalf("%+v", n)
	}
	later := e.clk.Now().Add(100 * time.Hour).UTC()
	ev := func(b obj) {
		b["id"], b["type"] = ids.NewULID(), "update"
		if code := e.do("POST", "/agent/v1/asks/"+q.ID+"/events", tok, b, &v); code != 201 {
			t.Fatal(code)
		}
	}
	ev(obj{"expires": later})
	ev(obj{"title": "Restart it?"})
	a, _ := loadAsk(context.Background(), e.srv.db, q.ID)
	if !a.Expires.Equal(later) || !v.Expires.Equal(later) || v.Title != "Restart it?" {
		t.Fatalf("an update undid an earlier one: %v %v", a.Expires, v.Expires)
	}
}
