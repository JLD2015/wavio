package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/jld2015/wavio/internal/ids"
	"github.com/jld2015/wavio/internal/jcs"
	"github.com/jld2015/wavio/internal/model"
)

// askRow is an Ask as stored: the submitted body plus the columns the
// server needs to query on. The Ask's full current form is replayed from its
// events (see view).
type askRow struct {
	ID, Agent, Principal, Body, BodyHash  string
	Kind, Mode, Topic, Urgency, Assurance string
	Dedupe, Digest, State, MergedInto     string
	NotBefore, NextReminder               *time.Time
	Expires, CreatedAt, UpdatedAt         time.Time
	Reminders                             int
	Seq                                   int64

	// Proto is the protocol version the Ask was made under, and Key its 2.0
	// key. The rest is state both versions share.
	Proto, Key, Always, Previous, UsedEvent string
	Revision, Repeats                       int
	DeferredUntil, ReleasedAt, ShownAt      *time.Time
	UsedAt, NextRepeat                      *time.Time
}

func (a *askRow) v2() bool { return a.Proto == model.Version2 }

const askCols = `id, agent, principal, body, body_hash, kind, mode, topic, urgency, assurance,
 COALESCE(dedupe,''), COALESCE(digest,''), state, COALESCE(merged_into,''), not_before, next_reminder,
 expires, created_at, updated_at, reminders, seq,
 proto, COALESCE(ask_key,''), COALESCE(always,''), COALESCE(previous,''), COALESCE(used_event,''), revision, repeats,
 deferred_until, released_at, shown_at, used_at, next_repeat`

type scanner interface{ Scan(...any) error }

func scanAsk(sc scanner) (*askRow, error) {
	var a askRow
	var nb, nr, du, ra, sa, usa, nrep sql.NullString
	var exp, ca, ua string
	err := sc.Scan(&a.ID, &a.Agent, &a.Principal, &a.Body, &a.BodyHash, &a.Kind, &a.Mode, &a.Topic, &a.Urgency,
		&a.Assurance, &a.Dedupe, &a.Digest, &a.State, &a.MergedInto, &nb, &nr, &exp, &ca, &ua, &a.Reminders, &a.Seq,
		&a.Proto, &a.Key, &a.Always, &a.Previous, &a.UsedEvent, &a.Revision, &a.Repeats, &du, &ra, &sa, &usa, &nrep)
	if err != nil {
		return nil, err
	}
	a.NotBefore, a.NextReminder = optTS(nb), optTS(nr)
	a.DeferredUntil, a.ReleasedAt, a.ShownAt, a.UsedAt, a.NextRepeat = optTS(du), optTS(ra), optTS(sa), optTS(usa), optTS(nrep)
	a.Expires, a.CreatedAt, a.UpdatedAt = parseTS(exp), parseTS(ca), parseTS(ua)
	return &a, nil
}

type queryer interface {
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
}

func loadAsk(ctx context.Context, q queryer, id string) (*askRow, error) {
	return scanAsk(q.QueryRowContext(ctx, `SELECT `+askCols+` FROM asks WHERE id = ?`, id))
}

func queryAsks(ctx context.Context, q queryer, where string, args ...any) ([]*askRow, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+askCols+` FROM asks WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*askRow
	for rows.Next() {
		a, err := scanAsk(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// eventRow is one immutable entry in an Ask's log, or a principal-level
// change (settings, devices, agents, policies) when Ask is empty.
type eventRow struct {
	Seq       int64           `json:"seq"`
	ID        string          `json:"id"`
	Ask       string          `json:"ask,omitempty"`
	Principal string          `json:"-"`
	Agent     string          `json:"-"`
	Type      string          `json:"type"`
	Actor     string          `json:"actor"`
	State     string          `json:"state,omitempty"`
	Body      json.RawMessage `json:"body"`
	BodyHash  string          `json:"-"`
	At        time.Time       `json:"at"`
}

const eventCols = `seq, id, COALESCE(ask,''), principal, COALESCE(agent,''), type, actor, COALESCE(state,''), body, body_hash, at`

func scanEvent(sc scanner) (*eventRow, error) {
	var e eventRow
	var body, at string
	if err := sc.Scan(&e.Seq, &e.ID, &e.Ask, &e.Principal, &e.Agent, &e.Type, &e.Actor, &e.State, &body, &e.BodyHash, &at); err != nil {
		return nil, err
	}
	e.Body = json.RawMessage(body)
	e.At = parseTS(at)
	return &e, nil
}

func queryEvents(ctx context.Context, q queryer, where string, args ...any) ([]*eventRow, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+eventCols+` FROM events WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*eventRow
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func bodyHash(b []byte) string {
	c, err := jcs.Canonicalize(b)
	if err != nil {
		c = b
	}
	sum := sha256.Sum256(c)
	return hex.EncodeToString(sum[:])
}

// txn is a write transaction that remembers whom to wake and push once it
// commits.
type txn struct {
	*sql.Tx
	ctx        context.Context
	s          *Server
	now        time.Time
	principals map[string]bool
	agents     map[string]bool
	pushes     []pushJob
}

func (s *Server) withTx(ctx context.Context, fn func(t *txn) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	t := &txn{Tx: tx, ctx: ctx, s: s, now: s.now(), principals: map[string]bool{}, agents: map[string]bool{}}
	if err := fn(t); err != nil {
		tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for p := range t.principals {
		s.waiters.notify("p:" + p)
	}
	for a := range t.agents {
		s.waiters.notify("a:" + a)
	}
	for _, j := range t.pushes {
		s.push(j)
	}
	return nil
}

// event appends an event to an Ask's log and moves it to newState ("" keeps
// the state). Event ids are unique across the server.
func (t *txn) event(a *askRow, id, typ, actor string, body any, newState string) (*eventRow, error) {
	return t.eventOf(a, id, typ, actor, body, newState, "")
}

// eventOf is event for a request that is idempotent by its own bytes: hash is
// the body hash to compare a repeat with ("" for the stored body's).
func (t *txn) eventOf(a *askRow, id, typ, actor string, body any, newState, hash string) (*eventRow, error) {
	if id == "" {
		id = ids.NewULID()
	}
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	if newState == "" {
		newState = a.State
	}
	e := &eventRow{ID: id, Ask: a.ID, Principal: a.Principal, Agent: a.Agent, Type: typ, Actor: actor, State: newState, Body: b, BodyHash: hash, At: t.now}
	if hash == "" {
		e.BodyHash = bodyHash(b)
	}
	res, err := t.ExecContext(t.ctx, `INSERT INTO events (id, ask, principal, agent, type, actor, state, body, body_hash, at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		e.ID, e.Ask, e.Principal, e.Agent, e.Type, e.Actor, e.State, string(b), e.BodyHash, ts(t.now))
	if err != nil {
		return nil, err
	}
	e.Seq, _ = res.LastInsertId()
	a.State, a.Seq, a.UpdatedAt = newState, e.Seq, t.now
	if _, err := t.ExecContext(t.ctx, `UPDATE asks SET state = ?, seq = ?, updated_at = ? WHERE id = ?`, a.State, a.Seq, ts(t.now), a.ID); err != nil {
		return nil, err
	}
	t.principals[a.Principal] = true
	t.agents[a.Agent] = true
	return e, nil
}

// principalEvent records a change to settings, devices, agents or policies,
// so clients' sync cursors pick it up.
func (t *txn) principalEvent(principal, typ, actor string, body any) error {
	b, _ := json.Marshal(body)
	_, err := t.ExecContext(t.ctx, `INSERT INTO events (id, principal, type, actor, body, body_hash, at) VALUES (?,?,?,?,?,?,?)`,
		ids.NewULID(), principal, typ, actor, string(b), bodyHash(b), ts(t.now))
	t.principals[principal] = true
	return err
}

func (t *txn) settings(principal string) (Settings, error) {
	var raw string
	if err := t.QueryRowContext(t.ctx, `SELECT settings FROM principals WHERE id = ?`, principal).Scan(&raw); err != nil {
		return Settings{}, err
	}
	return parseSettings(raw), nil
}

func (t *txn) setReminder(a *askRow, at *time.Time, reminders int) error {
	a.NextReminder, a.Reminders = at, reminders
	_, err := t.ExecContext(t.ctx, `UPDATE asks SET next_reminder = ?, reminders = ? WHERE id = ?`, nullTS(at), reminders, a.ID)
	return err
}

// maySend reports whether an Ask may be released or pushed now: any time
// outside quiet hours, and in them only a critical Ask from an agent the
// person lets interrupt.
func (t *txn) maySend(a *askRow, st Settings) bool {
	return !st.Quiet(t.now) || (a.Urgency == "critical" && t.mayInterrupt(a.Principal, a.Agent))
}

func (t *txn) mayInterrupt(principal, agent string) bool {
	var ok bool
	t.QueryRowContext(t.ctx, `SELECT may_interrupt FROM grants WHERE principal = ? AND agent = ?`, principal, agent).Scan(&ok)
	return ok
}

// deliver decides whether a submitted or held Ask is held (not_before, quiet
// hours) or released to the principal's apps, and pushes when released.
func (t *txn) deliver(a *askRow, st Settings) error {
	if a.MergedInto != "" || (a.State != model.Submitted && a.State != model.Held) {
		return nil
	}
	hold := ""
	switch {
	case a.NotBefore != nil && a.NotBefore.After(t.now):
		hold = "not_before"
	case !t.maySend(a, st):
		hold = "quiet_hours"
	}
	if hold != "" {
		if a.State == model.Held {
			return nil
		}
		_, err := t.event(a, "", "state", "server", map[string]any{"reason": hold}, model.Held)
		if err != nil {
			return err
		}
		return t.mirror(a, model.Held)
	}
	if _, err := t.event(a, "", "state", "server", map[string]any{}, model.Delivered); err != nil {
		return err
	}
	a.ReleasedAt = &t.now
	if _, err := t.ExecContext(t.ctx, `UPDATE asks SET released_at = ? WHERE id = ?`, ts(t.now), a.ID); err != nil {
		return err
	}
	if err := t.announce(a, st); err != nil {
		return err
	}
	return t.mirror(a, model.Delivered)
}

// announce tells the person about an Ask that waits for them: new, asking
// something more, raised to critical, or back after "Later". It pushes now, or
// when quiet hours end, and starts the reminders and a critical Ask's repeats.
func (t *txn) announce(a *askRow, st Settings) error {
	next := t.now.Add(time.Duration(st.ReminderHours) * time.Hour)
	if err := t.setReminder(a, &next, a.Reminders); err != nil {
		return err
	}
	if err := t.setRepeat(a, 0, a.Urgency == "critical"); err != nil {
		return err
	}
	if !t.maySend(a, st) {
		return t.later(a, "ask")
	}
	t.pushes = append(t.pushes, pushJob{principal: a.Principal, event: "ask", ask: a.ID, urgency: a.Urgency})
	return t.later(a, "")
}

// later keeps a push for when quiet hours end; "" forgets one.
func (t *txn) later(a *askRow, event string) error {
	_, err := t.ExecContext(t.ctx, `UPDATE asks SET pending_push = ? WHERE id = ?`, nullStr(event), a.ID)
	return err
}

// tell pushes an event about a closed Ask, once, after quiet hours.
func (t *txn) tell(a *askRow, st Settings, event string) error {
	if st.Quiet(t.now) {
		return t.later(a, event)
	}
	t.pushes = append(t.pushes, pushJob{principal: a.Principal, event: event, ask: a.ID, urgency: "normal"})
	return t.later(a, "")
}

// repeatAfter is how long after each push a critical Ask that nobody opened is
// pushed again: at 5, 15 and 30 minutes, and then every hour.
func repeatAfter(n int) time.Duration {
	if steps := []time.Duration{5, 10, 15}; n < len(steps) {
		return steps[n] * time.Minute
	}
	return time.Hour
}

// setRepeat schedules repeat n (from 0) of a critical Ask, or stops them.
func (t *txn) setRepeat(a *askRow, n int, on bool) error {
	a.Repeats, a.NextRepeat = n, nil
	if on {
		at := t.now.Add(repeatAfter(n))
		a.NextRepeat = &at
	}
	_, err := t.ExecContext(t.ctx, `UPDATE asks SET repeats = ?, next_repeat = ? WHERE id = ?`, n, nullTS(a.NextRepeat), a.ID)
	return err
}

// quieten stops everything that would remind the person of an Ask.
func (t *txn) quieten(a *askRow) error {
	if err := t.setReminder(a, nil, a.Reminders); err != nil {
		return err
	}
	if err := t.setRepeat(a, 0, false); err != nil {
		return err
	}
	return t.later(a, "")
}

// setDeferred puts an Ask off until a time, or ends that (nil).
func (t *txn) setDeferred(a *askRow, until *time.Time) error {
	a.DeferredUntil = until
	_, err := t.ExecContext(t.ctx, `UPDATE asks SET deferred_until = ? WHERE id = ?`, nullTS(until), a.ID)
	return err
}

func (t *txn) syncPush(principal string) {
	t.pushes = append(t.pushes, pushJob{principal: principal, event: "sync", urgency: "low"})
}

// closedPush tells the person's devices that an Ask they were notified of
// is no longer needed (withdrawn by its agent, or expired), so the app can
// take its notification off the lock screen without being opened. Asks that
// were never released to the apps (held for quiet hours) had no
// notification, so they need only a sync. In quiet hours, when agents tidy
// up, the push waits until they end; an open app hears of it at once.
func (t *txn) closedPush(a *askRow, prev string) error {
	if a.MergedInto == "" && model.Answerable(prev) {
		st, err := t.settings(a.Principal)
		if err != nil {
			return err
		}
		if !st.Quiet(t.now) {
			t.pushes = append(t.pushes, pushJob{principal: a.Principal, event: "closed", ask: a.ID, urgency: "low"})
			return nil
		}
		if err := t.later(a, "closed"); err != nil {
			return err
		}
	}
	t.syncPush(a.Principal)
	return nil
}

// secondaries are Asks merged into a by deduplication.
func (t *txn) secondaries(a *askRow) ([]*askRow, error) {
	return queryAsks(t.ctx, t, `merged_into = ? ORDER BY created_at`, a.ID)
}

// mirror copies a primary's delivery state onto its open secondaries.
func (t *txn) mirror(a *askRow, state string) error {
	secs, err := t.secondaries(a)
	if err != nil {
		return err
	}
	for _, sec := range secs {
		if model.Terminal(sec.State) || sec.State == model.Answered || sec.State == state {
			continue
		}
		if _, err := t.event(sec, "", "state", "server", map[string]any{"mirrors": a.ID}, state); err != nil {
			return err
		}
	}
	return nil
}

// promote hands a primary's place to its oldest open secondary when the
// primary ends without an answer (withdrawn or expired).
func (t *txn) promote(a *askRow) error {
	secs, err := t.secondaries(a)
	if err != nil || len(secs) == 0 {
		return err
	}
	var heir *askRow
	for _, sec := range secs {
		if !model.Terminal(sec.State) && sec.State != model.Answered && sec.Expires.After(t.now) {
			heir = sec
			break
		}
	}
	if heir == nil {
		return nil
	}
	if _, err := t.ExecContext(t.ctx, `UPDATE asks SET merged_into = NULL WHERE id = ?`, heir.ID); err != nil {
		return err
	}
	if _, err := t.ExecContext(t.ctx, `UPDATE asks SET merged_into = ? WHERE merged_into = ?`, heir.ID, a.ID); err != nil {
		return err
	}
	heir.MergedInto = ""
	if _, err := t.event(heir, "", "promoted", "server", map[string]any{"from": a.ID}, ""); err != nil {
		return err
	}
	st, err := t.settings(heir.Principal)
	if err != nil {
		return err
	}
	if heir.State == model.Submitted || heir.State == model.Held {
		return t.deliver(heir, st)
	}
	next := t.now.Add(time.Duration(st.ReminderHours) * time.Hour)
	if err := t.setReminder(heir, &next, heir.Reminders); err != nil {
		return err
	}
	return t.setRepeat(heir, 0, heir.Urgency == "critical" && heir.State == model.Delivered)
}

// expire closes an Ask whose time has passed: nobody answered it, or it is an
// approval that nobody used, which the person is told.
func (t *txn) expire(a *askRow) error {
	prev := a.State
	unused := a.v2() && a.Kind == "approval" && prev == model.Answered
	reason := "expires passed"
	if unused {
		reason = "approved, but not used in time"
	}
	if _, err := t.event(a, "", "state", "server", map[string]any{"reason": reason}, model.Expired); err != nil {
		return err
	}
	if err := t.quieten(a); err != nil {
		return err
	}
	st, err := t.settings(a.Principal)
	if err != nil {
		return err
	}
	switch {
	case unused:
		return t.tell(a, st, "unused")
	case a.Always != "":
		// It ran out with a wish on it, so the wish was not kept.
		return t.tell(a, st, "rule_not_kept")
	case a.MergedInto == "":
		if err := t.promote(a); err != nil {
			return err
		}
		return t.closedPush(a, prev)
	}
	return nil
}

// overdue reports whether an Ask's time has passed: unanswered, or approved
// and never used. Any other answer waits for its agent.
func (t *txn) overdue(a *askRow) (bool, error) {
	if model.Terminal(a.State) || a.Expires.After(t.now) {
		return false, nil
	}
	if a.State != model.Answered {
		return true, nil
	}
	if !a.v2() || a.Kind != "approval" || a.UsedAt != nil {
		return false, nil
	}
	r, err := latestResponse(t.ctx, t, a.ID)
	return err == nil && r != nil && r.Outcome == "approved", err
}

// latestResponse is the last response the server accepted on an Ask, as it is
// stored, or nil.
func latestResponse(ctx context.Context, q queryer, ask string) (*model.Response, error) {
	evs, err := queryEvents(ctx, q, `ask = ? AND type = 'response' ORDER BY seq DESC LIMIT 1`, ask)
	if err != nil || len(evs) == 0 {
		return nil, err
	}
	var r model.Response
	return &r, json.Unmarshal(evs[0].Body, &r)
}

// Tick expires Asks, releases held ones, brings back what was put off, and
// sends reminders and repeats. Run calls it.
func (s *Server) Tick(ctx context.Context) error {
	return s.withTx(ctx, func(t *txn) error {
		now := ts(t.now)
		cache := map[string]Settings{}
		get := func(p string) (Settings, error) {
			if st, ok := cache[p]; ok {
				return st, nil
			}
			st, err := t.settings(p)
			cache[p] = st
			return st, err
		}
		// each runs fn on every Ask that matches, read afresh: an earlier one
		// (a promote) may have changed it.
		each := func(where string, args []any, fn func(a *askRow, st Settings) error) error {
			list, err := queryAsks(ctx, t, where, args...)
			if err != nil {
				return err
			}
			for _, a := range list {
				if a, err = loadAsk(ctx, t, a.ID); err != nil {
					return err
				}
				st, err := get(a.Principal)
				if err != nil {
					return err
				}
				if err := fn(a, st); err != nil {
					return err
				}
			}
			return nil
		}

		if err := each(`state NOT IN ('resolved','expired','withdrawn') AND expires <= ?`, []any{now}, func(a *askRow, _ Settings) error {
			if due, err := t.overdue(a); err != nil || !due {
				return err
			}
			return t.expire(a)
		}); err != nil {
			return err
		}
		if err := each(`state IN ('submitted','held') AND merged_into IS NULL`, nil, func(a *askRow, st Settings) error {
			return t.deliver(a, st)
		}); err != nil {
			return err
		}
		const waiting = `state IN ('delivered','seen','input_required') AND merged_into IS NULL`
		// Back after "Later".
		if err := each(waiting+` AND deferred_until <= ?`, []any{now}, func(a *askRow, st Settings) error {
			if !t.maySend(a, st) {
				return nil
			}
			if _, err := t.event(a, "", "state", "server", map[string]any{"reason": "put off until now"}, ""); err != nil {
				return err
			}
			if err := t.setDeferred(a, nil); err != nil {
				return err
			}
			return t.announce(a, st)
		}); err != nil {
			return err
		}
		// Pushes that waited for quiet hours to end.
		if err := each(`pending_push IS NOT NULL`, nil, func(a *askRow, st Settings) error {
			if !t.maySend(a, st) {
				return nil
			}
			var ev string
			if err := t.QueryRowContext(ctx, `SELECT COALESCE(pending_push,'') FROM asks WHERE id = ?`, a.ID).Scan(&ev); err != nil || ev == "" {
				return err
			}
			if ev != "ask" && st.Quiet(t.now) {
				return nil
			}
			if ev != "ask" || (model.Answerable(a.State) && a.DeferredUntil == nil) {
				urgency := a.Urgency
				if ev == "closed" {
					urgency = "low"
				} else if ev != "ask" {
					urgency = "normal"
				}
				t.pushes = append(t.pushes, pushJob{principal: a.Principal, event: ev, ask: a.ID, urgency: urgency})
			}
			return t.later(a, "")
		}); err != nil {
			return err
		}
		remind := func(a *askRow, st Settings) error {
			n := a.Reminders + 1
			urgency := a.Urgency
			if n >= st.EscalateAfter && urgency == "low" {
				urgency = "normal"
				if _, err := t.ExecContext(ctx, `UPDATE asks SET urgency = ? WHERE id = ?`, urgency, a.ID); err != nil {
					return err
				}
				a.Urgency = urgency
			}
			if _, err := t.event(a, "", "reminded", "server", map[string]any{"count": n, "urgency": urgency}, ""); err != nil {
				return err
			}
			t.pushes = append(t.pushes, pushJob{principal: a.Principal, event: "reminder", ask: a.ID, urgency: urgency})
			next := t.now.Add(time.Duration(st.ReminderHours) * time.Hour)
			return t.setReminder(a, &next, n)
		}
		// A critical Ask nobody has opened.
		if err := each(waiting+` AND deferred_until IS NULL AND next_repeat <= ?`, []any{now}, func(a *askRow, st Settings) error {
			if !t.maySend(a, st) {
				return nil
			}
			if err := remind(a, st); err != nil {
				return err
			}
			return t.setRepeat(a, a.Repeats+1, true)
		}); err != nil {
			return err
		}
		if err := each(waiting+` AND deferred_until IS NULL AND next_reminder <= ?`, []any{now}, func(a *askRow, st Settings) error {
			if !t.maySend(a, st) {
				return nil
			}
			return remind(a, st)
		}); err != nil {
			return err
		}
		_, err := t.ExecContext(ctx, `DELETE FROM receipts WHERE created_at < ?`, ts(t.now.Add(-7*24*time.Hour)))
		return err
	})
}

// ---- Views ----

// AgentInfo is how an app shows who is asking. Only agents the server
// authenticated can create Asks, so this is verified, not claimed.
type AgentInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Operator string `json:"operator"`
}

type FollowUp struct {
	ID             string                `json:"id"`
	Title          string                `json:"title"`
	Detail         string                `json:"detail,omitempty"`
	Facts          []model.Fact          `json:"facts,omitempty"`
	Answer         *model.AnswerSpec     `json:"answer,omitempty"`
	Recommendation *model.Recommendation `json:"recommendation,omitempty"`
	At             time.Time             `json:"at"`
}

type Resolution struct {
	ID       string    `json:"id"`
	Response string    `json:"response,omitempty"`
	Result   string    `json:"result"`
	Text     string    `json:"text"`
	Rule     *Rule     `json:"rule,omitempty"`
	At       time.Time `json:"at"`
}

// Rule is what became of a lasting answer: the words the agent's instructions
// now hold, or why they don't.
type Rule struct {
	Kept bool   `json:"kept"`
	Text string `json:"text"`
	// Wish is what the person said, so that the two can be shown together.
	Wish string `json:"wish,omitempty"`
}

type Withdrawal struct {
	ID           string    `json:"id"`
	Reason       string    `json:"reason,omitempty"`
	SupersededBy string    `json:"superseded_by,omitempty"`
	At           time.Time `json:"at"`
}

// AskView is an Ask as it stands now: the submitted Ask with its updates,
// follow-up, responses and resolution applied from its log.
type AskView struct {
	model.Ask
	AgentInfo  AgentInfo        `json:"agent_info"`
	State      string           `json:"state"`
	FollowUp   *FollowUp        `json:"follow_up,omitempty"`
	Responses  []model.Response `json:"responses"`
	Resolution *Resolution      `json:"resolution,omitempty"`
	Withdrawal *Withdrawal      `json:"withdrawal,omitempty"`
	Reminders  int              `json:"reminders"`
	AlsoFor    []AgentInfo      `json:"also_for,omitempty"`
	MergedInto string           `json:"merged_into,omitempty"`
	Created    time.Time        `json:"created"`
	Updated    time.Time        `json:"updated"`
	Version    string           `json:"version"`
	Log        []*eventRow      `json:"log,omitempty"`

	// The answers its follow-ups asked for, by follow-up id.
	followUps map[string]*model.AnswerSpec
	events    []*eventRow
}

// specOf is the answer a response replies to.
func (v *AskView) specOf(r *model.Response) *model.AnswerSpec {
	if f, ok := v.followUps[r.FollowUp]; ok && r.FollowUp != "" {
		return f
	}
	return v.Answer
}

type askUpdate struct {
	Title     *string       `json:"title,omitempty"`
	Detail    *string       `json:"detail,omitempty"`
	Facts     *[]model.Fact `json:"facts,omitempty"`
	Urgency   *string       `json:"urgency,omitempty"`
	Expires   *time.Time    `json:"expires,omitempty"`
	NotBefore *time.Time    `json:"not_before,omitempty"`
}

// apply puts an update's changes on an Ask.
func (u askUpdate) apply(a *model.Ask) {
	if u.Title != nil {
		a.Title = *u.Title
	}
	if u.Detail != nil {
		a.Detail = *u.Detail
	}
	if u.Facts != nil {
		a.Facts = *u.Facts
	}
	if u.Urgency != nil {
		a.Urgency = *u.Urgency
	}
	if u.Expires != nil {
		a.Expires = *u.Expires
	}
	if u.NotBefore != nil {
		a.NotBefore = u.NotBefore
	}
}

func (s *Server) agentInfo(ctx context.Context, q queryer, id string) AgentInfo {
	info := AgentInfo{ID: id, Operator: model.Operator(id), Name: id}
	q.QueryRowContext(ctx, `SELECT display_name FROM agents WHERE id = ?`, id).Scan(&info.Name)
	return info
}

func (s *Server) view(ctx context.Context, q queryer, a *askRow, withLog bool, forClient bool) (*AskView, error) {
	v := &AskView{State: a.State, Reminders: a.Reminders, Created: a.CreatedAt, Updated: a.UpdatedAt, Version: strconv.FormatInt(a.Seq, 10), Responses: []model.Response{}}
	if err := json.Unmarshal([]byte(a.Body), &v.Ask); err != nil {
		return nil, err
	}
	v.Urgency = a.Urgency
	v.AgentInfo = s.agentInfo(ctx, q, a.Agent)
	evs, err := queryEvents(ctx, q, `ask = ? ORDER BY seq`, a.ID)
	if err != nil {
		return nil, err
	}
	for _, e := range evs {
		switch e.Type {
		case "updated":
			var u askUpdate
			json.Unmarshal(e.Body, &u)
			u.apply(&v.Ask)
			v.Urgency = a.Urgency
		case "update":
			var u ask2Update
			json.Unmarshal(e.Body, &u)
			u.apply(&v.Ask)
			v.Urgency = a.Urgency
		case "follow_up":
			var f FollowUp
			json.Unmarshal(e.Body, &f)
			f.At = e.At
			v.FollowUp = &f
			if v.followUps == nil {
				v.followUps = map[string]*model.AnswerSpec{}
			}
			v.followUps[f.ID] = f.Answer
		case "response":
			var r model.Response
			json.Unmarshal(e.Body, &r)
			v.Responses = append(v.Responses, r)
		case "resolved", "resolve":
			var r Resolution
			json.Unmarshal(e.Body, &r)
			r.At = e.At
			v.Resolution = &r
		case "withdrawn", "withdraw":
			var w Withdrawal
			json.Unmarshal(e.Body, &w)
			w.At = e.At
			v.Withdrawal = &w
		}
	}
	v.events = evs
	if withLog {
		v.Log = evs
	}
	if forClient {
		secs, err := queryAsks(ctx, q, `merged_into = ? AND state NOT IN ('expired','withdrawn')`, a.ID)
		if err != nil {
			return nil, err
		}
		for _, sec := range secs {
			v.AlsoFor = append(v.AlsoFor, s.agentInfo(ctx, q, sec.Agent))
		}
		// Clients see the Ask, not the server's bookkeeping for agents.
		v.Dedupe = ""
	} else {
		v.MergedInto = a.MergedInto
	}
	return v, nil
}

var errNotFound = errors.New("not found")
