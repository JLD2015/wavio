package server

import (
	"context"
	"testing"
	"time"
)

// Agents tidy up at night. In quiet hours the news that an Ask is no longer
// needed waits until they end, like every other push (Client API, section 9).
func TestClosedPushWaitsForQuietHours(t *testing.T) {
	e := newEnv(t)
	tok := e.agent(otto, "Otto (finance)")
	e.phone2()
	ctx := context.Background()
	night := time.Date(2026, 12, 9, 2, 0, 0, 0, e.clk.Now().Location())
	drain := func() (got []string) {
		e.srv.WaitPushes()
		for len(e.pushes) > 0 {
			n := (<-e.pushes).Notification
			if n.Event != "sync" {
				got = append(got, n.Event+" "+n.Urgency+" "+n.Ask)
			}
		}
		return
	}
	ask := func(key string) string {
		return e.want2(201, "", "POST", "/agent/v1/asks", tok, obj{"key": key, "title": "Which day?", "expires": night.Add(30 * time.Minute)})["id"].(string)
	}
	withdrawn, expired := ask("w"), ask("x")
	drain()

	e.clk.Set(night)
	e.event2(201, "", tok, withdrawn, obj{"type": "withdraw", "reason": "done"})
	e.clk.Add(time.Hour)
	e.srv.Tick(ctx) // the other one expires
	if got := drain(); len(got) != 0 {
		t.Fatalf("pushed in quiet hours: %v", got)
	}

	e.clk.Set(time.Date(2026, 12, 9, 7, 1, 0, 0, night.Location()))
	e.srv.Tick(ctx)
	got := drain()
	want := map[string]bool{"closed low " + withdrawn: true, "closed low " + expired: true}
	if len(got) != 2 || !want[got[0]] || !want[got[1]] || got[0] == got[1] {
		t.Fatalf("after quiet hours: %v", got)
	}
	e.srv.Tick(ctx)
	if got := drain(); len(got) != 0 {
		t.Fatalf("pushed twice: %v", got)
	}
}
