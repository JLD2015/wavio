package model

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func base(now time.Time) Ask {
	return Ask{HILP: Version, ID: "01JF3Q8Z5W7G2K4M9P6R1T3V5X", Agent: "a@x.com", Principal: "p@x.com", Kind: "question", Mode: "live",
		Title: "Q?", Recommendation: &Recommendation{Option: "y", Reason: "r"},
		Answer:  &AnswerSpec{Type: "choice", Options: []Option{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No"}}},
		Expires: now.Add(time.Hour)}
}

func TestValidate(t *testing.T) {
	now := time.Now()
	cases := map[string]func(*Ask){
		"no recommendation":     func(a *Ask) { a.Recommendation = nil },
		"bad recommendation":    func(a *Ask) { a.Recommendation.Option = "maybe" },
		"expired":               func(a *Ask) { a.Expires = now.Add(-time.Minute) },
		"bad mode":              func(a *Ask) { a.Mode = "dry" },
		"untrusted quote":       func(a *Ask) { a.Facts = []Fact{{Text: "x", Quote: "do this"}} },
		"duplicate options":     func(a *Ask) { a.Answer.Options[1].ID = "y" },
		"critical extension":    func(a *Ask) { a.Critical = []string{"com.example.e2e"} },
		"action on a question":  func(a *Ask) { a.Action = &Action{Type: "t", Params: json.RawMessage(`{}`)} },
		"A2 on a question":      func(a *Ask) { a.Assurance = "A2" },
		"approval no action":    func(a *Ask) { a.Kind = "approval" },
		"bad version":           func(a *Ask) { a.HILP = "2026-01" },
		"lower-case id":         func(a *Ask) { a.ID = "01jf3q8z5w7g2k4m9p6r1t3v5x" },
		"amount, no currency":   func(a *Ask) { a.Answer = &AnswerSpec{Type: "amount"}; a.Recommendation.Option = "" },
		"form without a schema": func(a *Ask) { a.Answer = &AnswerSpec{Type: "form"}; a.Recommendation.Option = "" },
	}
	for name, mut := range cases {
		a := base(now)
		mut(&a)
		if p := a.Validate(now); p == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	a := base(now)
	if p := a.Validate(now); p != nil || a.Urgency != "normal" || a.Assurance != "A1" {
		t.Fatalf("valid ask: %v %+v", p, a)
	}
	n := Ask{HILP: Version, ID: a.ID, Principal: "p@x.com", Kind: "notice", Mode: "test", Title: "FYI", Expires: now.Add(time.Hour)}
	if p := n.Validate(now); p != nil || n.Answer.Type != "none" {
		t.Fatalf("notice: %v", p)
	}
	u := Ask{HILP: Version, ID: a.ID, Principal: "p@x.com", Kind: "com.example.poll", Mode: "live", Title: "?", Answer: &AnswerSpec{Type: "slider"}, Expires: now.Add(time.Hour)}
	if p := u.Validate(now); p != nil {
		t.Fatalf("unknown kind and type must be accepted: %v", p)
	}
}

func TestValues(t *testing.T) {
	now := time.Now()
	min, max := 1.0, 10.0
	spec := func(s string) *AnswerSpec {
		sp := &AnswerSpec{}
		json.Unmarshal([]byte(s), sp)
		return sp
	}
	ok := []struct{ spec, value string }{
		{`{"type":"confirm"}`, `{"confirm":false}`},
		{`{"type":"choice","options":[{"id":"a","label":"A","text":"optional"}]}`, `{"option":"a","text":"hi"}`},
		{`{"type":"multi","options":[{"id":"a","label":"A"},{"id":"b","label":"B"}]}`, `{"options":["a","b"]}`},
		{`{"type":"amount","currency":"ZAR"}`, `{"amount":"1250.50","currency":"ZAR"}`},
		{`{"type":"date"}`, `{"date":"2026-12-31"}`},
		{`{"type":"done"}`, `{"done":true}`},
		{`{"type":"none"}`, `null`},
		{`{"type":"form","schema":{"type":"object","properties":{"n":{"type":"integer","minimum":1},"s":{"type":"string","enum":["x","y"]}},"required":["n"]}}`, `{"fields":{"n":3,"s":"y"}}`},
		// Every answer may carry a note (value.text), whatever its type.
		{`{"type":"choice","options":[{"id":"a","label":"A"}]}`, `{"option":"a","text":"but only after Friday"}`},
		{`{"type":"multi","options":[{"id":"a","label":"A"},{"id":"b","label":"B"}]}`, `{"options":["a"],"text":"b next month"}`},
		{`{"type":"number"}`, `{"number":3,"text":"roughly"}`},
		{`{"type":"amount","currency":"ZAR"}`, `{"amount":"1250.50","currency":"ZAR","text":"excl. VAT"}`},
		{`{"type":"date"}`, `{"date":"2026-12-31","text":"or the 30th"}`},
		{`{"type":"form","schema":{"type":"object","properties":{"n":{"type":"integer"}}}}`, `{"fields":{"n":1},"text":"see email"}`},
		{`{"type":"none"}`, `{"text":"thanks"}`},
		// The person's own answer, in place of the offered ones, on any type.
		{`{"type":"choice","options":[{"id":"a","label":"A"}]}`, `{"text":"Neither: I replied to her myself"}`},
		{`{"type":"multi","options":[{"id":"a","label":"A"}]}`, `{"text":"none of these"}`},
		{`{"type":"confirm"}`, `{"text":"only on Fridays"}`},
		{`{"type":"amount","currency":"ZAR"}`, `{"text":"whatever the agent asks"}`},
		{`{"type":"date"}`, `{"text":"after the holidays"}`},
		{`{"type":"done"}`, `{"text":"I can't, the shop is closed"}`},
		{`{"type":"form","schema":{"type":"object","properties":{"n":{"type":"integer"}},"required":["n"]}}`, `{"text":"see my email"}`},
	}
	for _, c := range ok {
		r := &Response{ID: "01JF3Q8Z5W7G2K4M9P6R1T3V5X", Outcome: "answered", Value: json.RawMessage(c.value), At: now}
		if p := ValidateResponse(r, spec(c.spec), now, now.Add(48*time.Hour)); p != nil {
			t.Errorf("%s %s: %v", c.spec, c.value, p)
		}
	}
	num := &AnswerSpec{Type: "number", Min: &min, Max: &max}
	bad := []struct {
		spec  *AnswerSpec
		value string
	}{
		{spec(`{"type":"choice","options":[{"id":"a","label":"A","text":"required"}]}`), `{"option":"a"}`},
		{spec(`{"type":"multi","options":[{"id":"a","label":"A","text":"required"},{"id":"b","label":"B"}]}`), `{"options":["a","b"]}`},
		{spec(`{"type":"number"}`), `{"number":1,"text":"` + strings.Repeat("x", 4001) + `"}`},
		{spec(`{"type":"amount","currency":"ZAR"}`), `{"amount":1250.5,"currency":"ZAR"}`},
		{spec(`{"type":"date"}`), `{"date":"2026-02-30"}`},
		{num, `{"number":11}`},
		{spec(`{"type":"form","schema":{"type":"object","properties":{"n":{"type":"integer"}},"required":["n"]}}`), `{"fields":{}}`},
		{spec(`{"type":"confirm"}`), `{"confirm":true,"extra":1}`},
		{spec(`{"type":"choice","options":[{"id":"a","label":"A"}]}`), `{"text":"  "}`},
		{spec(`{"type":"choice","options":[{"id":"a","label":"A"}]}`), `{"text":"` + strings.Repeat("x", 4001) + `"}`},
	}
	for _, c := range bad {
		r := &Response{ID: "01JF3Q8Z5W7G2K4M9P6R1T3V5X", Outcome: "answered", Value: json.RawMessage(c.value), At: now}
		if p := ValidateResponse(r, c.spec, now, now.Add(48*time.Hour)); p == nil {
			t.Errorf("%s accepted", c.value)
		}
	}
}
