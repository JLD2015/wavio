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
}

const askCols = `id, agent, principal, body, body_hash, kind, mode, topic, urgency, assurance,
 COALESCE(dedupe,''), COALESCE(digest,''), state, COALESCE(merged_into,''), not_before, next_reminder,
 expires, created_at, updated_at, reminders, seq`

type scanner interface{ Scan(...any) error }

func scanAsk(sc scanner) (*askRow, error) {
	var a askRow
	var nb, nr sql.NullString
	var exp, ca, ua string
	err := sc.Scan(&a.ID, &a.Agent, &a.Principal, &a.Body, &a.BodyHash, &a.Kind, &a.Mode, &a.Topic, &a.Urgency,
		&a.Assurance, &a.Dedupe, &a.Digest, &a.State, &a.MergedInto, &nb, &nr, &exp, &ca, &ua, &a.Reminders, &a.Seq)
	if err != nil {
		return nil, err
	}
	if nb.Valid {
		t := parseTS(nb.String)
		a.NotBefore = &t
	}
	if nr.Valid {
		t := parseTS(nr.String)
		a.NextReminder = &t
	}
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
	e := &eventRow{ID: id, Ask: a.ID, Principal: a.Principal, Agent: a.Agent, Type: typ, Actor: actor, State: newState, Body: b, BodyHash: bodyHash(b), At: t.now}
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
	case st.Quiet(t.now) && !st.BreaksThrough(a.Urgency):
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
	next := t.now.Add(time.Duration(st.ReminderHours) * time.Hour)
	if err := t.setReminder(a, &next, a.Reminders); err != nil {
		return err
	}
	t.pushes = append(t.pushes, pushJob{principal: a.Principal, event: "ask", ask: a.ID, urgency: a.Urgency})
	return t.mirror(a, model.Delivered)
}

// notifyOrQueue pushes now, or queues the push for after quiet hours by
// making a reminder due.
func (t *txn) notifyOrQueue(a *askRow, st Settings) error {
	if st.Quiet(t.now) && !st.BreaksThrough(a.Urgency) {
		now := t.now
		return t.setReminder(a, &now, a.Reminders)
	}
	t.pushes = append(t.pushes, pushJob{principal: a.Principal, event: "ask", ask: a.ID, urgency: a.Urgency})
	return nil
}

func (t *txn) syncPush(principal string) {
	t.pushes = append(t.pushes, pushJob{principal: principal, event: "sync", urgency: "low"})
}

// closedPush tells the person's devices that an Ask they were notified of
// is no longer needed (withdrawn by its agent, or expired), so the app can
// take its notification off the lock screen without being opened. Asks that
// were never released to the apps (held for quiet hours) had no
// notification, so they need only a sync.
func (t *txn) closedPush(a *askRow, prev string) {
	if a.MergedInto == "" && model.Answerable(prev) {
		t.pushes = append(t.pushes, pushJob{principal: a.Principal, event: "closed", ask: a.ID, urgency: "low"})
		return
	}
	t.syncPush(a.Principal)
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
	return t.setReminder(heir, &next, heir.Reminders)
}

// Tick expires Asks, releases held ones and sends reminders. Run calls it.
func (s *Server) Tick(ctx context.Context) error {
	return s.withTx(ctx, func(t *txn) error {
		now := ts(t.now)
		expired, err := queryAsks(ctx, t, `state IN ('submitted','held','delivered','seen','input_required') AND expires <= ?`, now)
		if err != nil {
			return err
		}
		for _, a := range expired {
			// An earlier promote in this loop may have changed the row.
			if a, err = loadAsk(ctx, t, a.ID); err != nil {
				return err
			}
			if model.Terminal(a.State) {
				continue
			}
			prev := a.State
			if _, err := t.event(a, "", "state", "server", map[string]any{"reason": "expires passed"}, model.Expired); err != nil {
				return err
			}
			if a.MergedInto == "" {
				if err := t.promote(a); err != nil {
					return err
				}
				t.closedPush(a, prev)
			}
		}
		held, err := queryAsks(ctx, t, `state IN ('submitted','held') AND merged_into IS NULL`)
		if err != nil {
			return err
		}
		cache := map[string]Settings{}
		get := func(p string) (Settings, error) {
			if st, ok := cache[p]; ok {
				return st, nil
			}
			st, err := t.settings(p)
			cache[p] = st
			return st, err
		}
		for _, a := range held {
			st, err := get(a.Principal)
			if err != nil {
				return err
			}
			if err := t.deliver(a, st); err != nil {
				return err
			}
		}
		due, err := queryAsks(ctx, t, `state IN ('delivered','seen','input_required') AND merged_into IS NULL AND next_reminder <= ?`, now)
		if err != nil {
			return err
		}
		for _, a := range due {
			st, err := get(a.Principal)
			if err != nil {
				return err
			}
			if st.Quiet(t.now) && !st.BreaksThrough(a.Urgency) {
				continue
			}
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
			next := t.now.Add(time.Duration(st.ReminderHours) * time.Hour)
			if err := t.setReminder(a, &next, n); err != nil {
				return err
			}
			t.pushes = append(t.pushes, pushJob{principal: a.Principal, event: "reminder", ask: a.ID, urgency: urgency})
		}
		return nil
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
	Answer         *model.AnswerSpec     `json:"answer"`
	Recommendation *model.Recommendation `json:"recommendation,omitempty"`
	At             time.Time             `json:"at"`
}

type Resolution struct {
	ID       string    `json:"id"`
	Response string    `json:"response,omitempty"`
	Result   string    `json:"result"`
	Text     string    `json:"text"`
	At       time.Time `json:"at"`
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
}

type askUpdate struct {
	Title     *string       `json:"title,omitempty"`
	Detail    *string       `json:"detail,omitempty"`
	Facts     *[]model.Fact `json:"facts,omitempty"`
	Urgency   *string       `json:"urgency,omitempty"`
	Expires   *time.Time    `json:"expires,omitempty"`
	NotBefore *time.Time    `json:"not_before,omitempty"`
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
			if u.Title != nil {
				v.Title = *u.Title
			}
			if u.Detail != nil {
				v.Detail = *u.Detail
			}
			if u.Facts != nil {
				v.Facts = *u.Facts
			}
			if u.Expires != nil {
				v.Expires = *u.Expires
			}
			if u.NotBefore != nil {
				v.NotBefore = u.NotBefore
			}
		case "follow_up":
			var f FollowUp
			json.Unmarshal(e.Body, &f)
			f.At = e.At
			v.FollowUp = &f
		case "response":
			var r model.Response
			json.Unmarshal(e.Body, &r)
			v.Responses = append(v.Responses, r)
		case "resolved":
			var r Resolution
			json.Unmarshal(e.Body, &r)
			r.At = e.At
			v.Resolution = &r
		case "withdrawn":
			var w Withdrawal
			json.Unmarshal(e.Body, &w)
			w.At = e.At
			v.Withdrawal = &w
		}
	}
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
