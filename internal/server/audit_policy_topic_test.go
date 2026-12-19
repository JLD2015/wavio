package server

import (
	"testing"

	"github.com/jld2015/wavio/internal/ids"
)

// W-25: a standing rule's topic was not validated and was matched with SQL
// LIKE, so "%" (or an "_" in a topic) made one rule reach Asks about other
// topics. Now the topic is validated like an Ask's, and matched literally.
func TestStandingRuleTopicIsLiteral(t *testing.T) {
	e := newEnv(t)
	tok := e.agent("otto.server@fernhill.example", "Otto (servers)")
	phone := e.signIn("iPhone")
	phone.enroll()

	answer := func(topic string) int {
		q := e.question("otto.server@fernhill.example")
		if c := e.do("PUT", "/agent/v1/asks/"+q.ID, tok, q, nil); c != 201 {
			t.Fatalf("ask %d", c)
		}
		ans := map[string]any{"outcome": "answered", "value": map[string]any{"option": "yes"}, "at": e.clk.Now(),
			"standing_rule": map[string]any{"text": "Always restart it", "topic": topic}}
		return e.do("PUT", "/client/v1/asks/"+q.ID+"/responses/"+ids.NewULID(), phone.token, ans, nil)
	}
	if c := answer("%"); c != 422 {
		t.Fatalf("a standing rule with topic %%: %d", c)
	}
	if c := answer("a_c"); c != 201 {
		t.Fatalf("a standing rule with topic a_c: %d", c)
	}
	var got struct {
		Policies []map[string]any `json:"policies"`
	}
	e.do("GET", "/agent/v1/policies?topic=abc/x", tok, nil, &got)
	if len(got.Policies) != 0 {
		t.Fatalf("a rule for a_c reached an Ask about abc/x: %v", got.Policies)
	}
	e.do("GET", "/agent/v1/policies?topic=a_c/x", tok, nil, &got)
	if len(got.Policies) != 1 {
		t.Fatalf("a rule for a_c did not reach a_c/x: %v", got.Policies)
	}

	// The app's list filter matches topics literally too.
	var list struct {
		Asks []map[string]any `json:"asks"`
	}
	if c := e.do("GET", "/client/v1/asks?state=all&topic=______", phone.token, nil, &list); c != 200 || len(list.Asks) != 0 {
		t.Fatalf("topic ______ listed %d Asks (%d)", len(list.Asks), c)
	}
}
