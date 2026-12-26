package server

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jld2015/wavio/internal/ids"
	"github.com/jld2015/wavio/internal/model"
)

// Notifications say who is asking and what, but keep private Asks' titles
// off the lock screen, and say nothing when the person chose "generic".
func TestNotificationPreview(t *testing.T) {
	e := newEnv(t)
	agent := "otto.accounting@fernhill.example"
	tok := e.agent(agent, "Otto (accounting)")
	ctx := context.Background()
	put := func(a model.Ask) string {
		t.Helper()
		if code := e.do("PUT", "/agent/v1/asks/"+a.ID, tok, a, nil); code != 201 {
			t.Fatalf("create %d", code)
		}
		e.srv.WaitPushes()
		return a.ID
	}

	plain := put(e.question(agent))
	if p := e.srv.preview(ctx, pushJob{ask: plain}); p == nil || p.Agent != "Otto (accounting)" || p.Kind != "question" || p.Title != "Restart the website container?" {
		t.Fatalf("default preview %+v", p)
	}

	q := e.question(agent)
	q.Facts = append(q.Facts, model.Fact{Text: "Card ending 4242", Sensitive: true})
	if p := e.srv.preview(ctx, pushJob{ask: put(q)}); p == nil || p.Agent != "Otto (accounting)" || p.Title != "" {
		t.Fatalf("sensitive fact %+v", p)
	}

	pay := e.question(agent)
	pay.Kind, pay.Title = "approval", "Pay Northgrid Energy R 4 210.55 from Main account 1234?"
	pay.Answer, pay.Recommendation = &model.AnswerSpec{Type: "confirm"}, &model.Recommendation{Value: json.RawMessage(`{"confirm":true}`), Reason: "Due Friday"}
	pay.Action = &model.Action{Type: "bank.payment", Params: json.RawMessage(`{"amount":"4210.55 ZAR"}`)}
	pay.Action.Digest, _ = model.ActionDigest("live", pay.Action)
	if p := e.srv.preview(ctx, pushJob{ask: put(pay)}); p == nil || p.Kind != "approval" || p.Title != "" {
		t.Fatalf("action approval %+v", p)
	}

	st := DefaultSettings()
	st.LockScreen = "generic"
	raw, _ := json.Marshal(st)
	if _, err := e.srv.db.Exec(`UPDATE principals SET settings = ? WHERE id = ?`, string(raw), principal); err != nil {
		t.Fatal(err)
	}
	if p := e.srv.preview(ctx, pushJob{ask: plain}); p != nil {
		t.Fatalf("generic preview %+v", p)
	}
}

// A withdrawn Ask takes its notification away: the devices get a "closed"
// wake-up naming the Ask (and nothing else), with the new open count.
func TestWithdrawClosesNotification(t *testing.T) {
	e := newEnv(t)
	agent := "otto.accounting@fernhill.example"
	tok := e.agent(agent, "Otto (accounting)")
	phone := e.signIn("Sam's iPhone")
	phone.enroll()
	if code := e.do("PUT", "/client/v1/pushers", phone.token, map[string]any{"kind": "gateway", "app_id": "a", "pushkey": "k", "url": e.gw.URL}, nil); code != 200 {
		t.Fatalf("pusher %d", code)
	}
	q := e.question(agent)
	if code := e.do("PUT", "/agent/v1/asks/"+q.ID, tok, q, nil); code != 201 {
		t.Fatalf("create %d", code)
	}
	if n := e.nextPush(t); n.Notification.Event != "ask" {
		t.Fatalf("first push %+v", n.Notification)
	}
	var v AskView
	if code := e.do("POST", "/agent/v1/asks/"+q.ID+"/events", tok, map[string]any{"id": ids.NewULID(), "type": "withdraw", "reason": "You replied to the email yourself"}, &v); code != 201 || v.State != "withdrawn" {
		t.Fatalf("withdraw %d %s", code, v.State)
	}
	n := e.nextPush(t)
	if n.Notification.Event != "closed" || n.Notification.Ask != q.ID || n.Notification.Counts["open"] != 0 {
		t.Fatalf("closed push %+v", n.Notification)
	}
	// The app's sync shows it withdrawn, with the reason.
	s := phone.sync("")
	for _, a := range s.Asks {
		if a.ID == q.ID && (a.State != "withdrawn" || a.Withdrawal == nil || a.Withdrawal.Reason != "You replied to the email yourself") {
			t.Fatalf("synced %+v", a)
		}
	}
	// A second withdraw is refused: the Ask is closed.
	if code := e.do("POST", "/agent/v1/asks/"+q.ID+"/events", tok, map[string]any{"id": ids.NewULID(), "type": "withdraw"}, nil); code != 409 {
		t.Fatalf("second withdraw %d", code)
	}
}

// A push that shows the person something waiting must not be held back by the
// push service: Apple delays "normal" ones until the device wakes.
func TestWebPushUrgency(t *testing.T) {
	for _, c := range []struct{ event, urgency, want string }{
		{"ask", "normal", "high"}, {"ask", "critical", "high"}, {"ask", "low", "low"},
		{"reminder", "normal", "high"}, {"unused", "normal", "high"}, {"closed", "normal", "low"},
	} {
		if got := webPushUrgency(pushJob{event: c.event, urgency: c.urgency}); got != c.want {
			t.Errorf("%s/%s: %s, want %s", c.event, c.urgency, got, c.want)
		}
	}
}
