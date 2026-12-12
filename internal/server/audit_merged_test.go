package server

import (
	"context"
	"testing"
	"time"

	"github.com/jld2015/wavio/internal/ids"
	"github.com/jld2015/wavio/internal/model"
)

func auditReq(e *env, agent, dedupe string, exp time.Duration) model.Ask {
	return model.Ask{HILP: model.Version, ID: ids.NewULID(), Agent: agent, Principal: principal, Kind: "request", Mode: "live",
		Title: "Upload the statements", Dedupe: dedupe, Expires: e.clk.Now().Add(exp)}
}

func visibleIDs(s syncResp) map[string]string {
	m := map[string]string{}
	for _, a := range s.Asks {
		m[a.ID] = a.State
	}
	return m
}

// A1: an agent resolving its unanswered primary leaves the other agents'
// merged Asks invisible forever.
func TestMergedAskSurvivesResolvedPrimary(t *testing.T) {
	e := newEnv(t)
	t1 := e.agent("otto.accounting@fernhill.example", "A")
	t2 := e.agent("otto.property@fernhill.example", "B")
	phone := e.signIn("iPhone")
	phone.enroll()
	a1, a2 := auditReq(e, "otto.accounting@fernhill.example", "k", 72*time.Hour), auditReq(e, "otto.property@fernhill.example", "k", 72*time.Hour)
	e.do("PUT", "/agent/v1/asks/"+a1.ID, t1, a1, nil)
	e.do("PUT", "/agent/v1/asks/"+a2.ID, t2, a2, nil)
	if code := e.do("POST", "/agent/v1/asks/"+a1.ID+"/events", t1, map[string]any{"id": ids.NewULID(), "type": "resolve", "text": "found it myself"}, nil); code != 201 {
		t.Fatalf("resolve %d", code)
	}
	e.srv.Tick(context.Background())
	var v AskView
	e.do("GET", "/agent/v1/asks/"+a2.ID, t2, nil, &v)
	if v.MergedInto != "" || v.State != "delivered" {
		t.Fatalf("B's Ask is orphaned: state=%s merged_into=%s", v.State, v.MergedInto)
	}
	if code := e.do("GET", "/client/v1/asks/"+a2.ID, phone.token, nil, nil); code != 200 {
		t.Fatalf("B's Ask not visible to the principal: %d", code)
	}
}

// A2: when a primary and its first secondary expire in the same tick, the
// remaining secondaries are re-pointed at an expired heir and never shown.
func TestMergedAskSurvivesExpiryChain(t *testing.T) {
	e := newEnv(t)
	tok := e.agent("otto.accounting@fernhill.example", "A")
	phone := e.signIn("iPhone")
	phone.enroll()
	a := auditReq(e, "otto.accounting@fernhill.example", "k", 24*time.Hour)
	b := auditReq(e, "otto.accounting@fernhill.example", "k", 24*time.Hour)
	c := auditReq(e, "otto.accounting@fernhill.example", "k", 96*time.Hour)
	for _, x := range []model.Ask{a, b, c} {
		e.clk.Add(time.Second)
		if code := e.do("PUT", "/agent/v1/asks/"+x.ID, tok, x, nil); code != 201 {
			t.Fatal(code)
		}
	}
	e.clk.Add(25 * time.Hour)
	if err := e.srv.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	var v AskView
	e.do("GET", "/agent/v1/asks/"+c.ID, tok, nil, &v)
	if v.MergedInto != "" {
		t.Fatalf("C (state %s) is merged into %s, which is expired: never shown", v.State, v.MergedInto)
	}
}

// A3: DisableAgent has the same stale-row problem.
func TestMergedAskSurvivesDisabledAgent(t *testing.T) {
	e := newEnv(t)
	t1 := e.agent("otto.accounting@fernhill.example", "A")
	t2 := e.agent("otto.property@fernhill.example", "B")
	a := auditReq(e, "otto.accounting@fernhill.example", "k", 72*time.Hour)
	b := auditReq(e, "otto.accounting@fernhill.example", "k", 72*time.Hour)
	c := auditReq(e, "otto.property@fernhill.example", "k", 72*time.Hour)
	e.do("PUT", "/agent/v1/asks/"+a.ID, t1, a, nil)
	e.clk.Add(time.Second)
	e.do("PUT", "/agent/v1/asks/"+b.ID, t1, b, nil)
	e.clk.Add(time.Second)
	e.do("PUT", "/agent/v1/asks/"+c.ID, t2, c, nil)
	if _, err := e.admin.DisableAgent(context.Background(), "otto.accounting@fernhill.example"); err != nil {
		t.Fatal(err)
	}
	var v AskView
	e.do("GET", "/agent/v1/asks/"+c.ID, t2, nil, &v)
	if v.MergedInto != "" {
		t.Fatalf("C (state %s) merged into withdrawn %s: never shown", v.State, v.MergedInto)
	}
}

// A4: a follow-up on a merged (secondary) Ask is accepted but can never be
// seen or answered.
func TestFollowUpOnMergedAskIsVisible(t *testing.T) {
	e := newEnv(t)
	t1 := e.agent("otto.accounting@fernhill.example", "A")
	t2 := e.agent("otto.property@fernhill.example", "B")
	phone := e.signIn("iPhone")
	phone.enroll()
	a1, a2 := auditReq(e, "otto.accounting@fernhill.example", "k", 72*time.Hour), auditReq(e, "otto.property@fernhill.example", "k", 72*time.Hour)
	e.do("PUT", "/agent/v1/asks/"+a1.ID, t1, a1, nil)
	e.do("PUT", "/agent/v1/asks/"+a2.ID, t2, a2, nil)
	e.do("PUT", "/client/v1/asks/"+a1.ID+"/responses/"+ids.NewULID(), phone.token, map[string]any{"outcome": "answered", "value": map[string]any{"done": true}, "at": e.clk.Now()}, nil)
	fid := ids.NewULID()
	code := e.do("POST", "/agent/v1/asks/"+a2.ID+"/events", t2, map[string]any{"id": fid, "type": "follow_up", "title": "Which account?", "answer": map[string]any{"type": "text"}}, nil)
	if code == 201 {
		if c := e.do("GET", "/client/v1/asks/"+a2.ID, phone.token, nil, nil); c != 200 {
			t.Fatalf("follow-up on merged Ask accepted (201) but the principal can't see it (%d) or answer it", c)
		}
	}
}
