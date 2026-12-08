package server

import (
	"context"
	"encoding/json"
	"testing"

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
