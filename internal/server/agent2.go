package server

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jld2015/wavio/internal/ids"
	"github.com/jld2015/wavio/internal/jcs"
	"github.com/jld2015/wavio/internal/model"
	"github.com/jld2015/wavio/internal/webauthn"
)

// The HILP 2.0 Agent API (docs/spec/2.0/agent-api.md).

func refuse(status int, code, detail string) *model.Problem {
	return &model.Problem{Status: status, Code: code, Detail: detail}
}

func invalid(detail string) *model.Problem { return refuse(422, "invalid", detail) }

// withAsk adds the Ask that is in the way, and its answer, to a refusal.
func (s *Server) withAsk(ctx context.Context, q queryer, a *askRow, p *model.Problem) error {
	v, err := s.view2(ctx, q, a, false)
	if err != nil {
		return err
	}
	p.Extra = map[string]any{"ask": v}
	if v.Response != nil {
		p.Extra["response"] = v.Response
	}
	return p
}

// created is the reply to an Ask.
type created struct {
	*View2
	Differs      *bool `json:"differs,omitempty"`
	MayInterrupt *bool `json:"may_interrupt,omitempty"`
}

// askingWhom is the principal of a new Ask, who must have allowed the agent.
func (t *txn) askingWhom(agent, principal string) (string, error) {
	if principal == "" {
		rows, err := t.QueryContext(t.ctx, `SELECT principal FROM grants WHERE agent = ? AND allowed = 1 LIMIT 2`, agent)
		if err != nil {
			return "", err
		}
		defer rows.Close()
		var ps []string
		for rows.Next() {
			var p string
			rows.Scan(&p)
			ps = append(ps, p)
		}
		switch len(ps) {
		case 0:
			return "", refuse(403, "not_allowed", "nobody has allowed this agent to ask")
		case 1:
			return ps[0], nil
		}
		return "", invalid("principal is required: this agent may ask more than one person")
	}
	if ok, err := t.allowed(principal, agent); err != nil {
		return "", err
	} else if !ok {
		return "", refuse(403, "not_allowed", "the principal has not allowed this agent to ask")
	}
	return principal, nil
}

func (t *txn) allowed(principal, agent string) (bool, error) {
	var ok bool
	err := t.QueryRowContext(t.ctx, `SELECT allowed FROM grants WHERE principal = ? AND agent = ?`, principal, agent).Scan(&ok)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return ok, err
}

// agentCreate opens an Ask, or finds the one its key already has.
func (s *Server) agentCreate(w http.ResponseWriter, r *http.Request, ag *agentCtx) {
	raw, p := readBody(w, r)
	if p != nil {
		writeProblem(w, p)
		return
	}
	var req struct {
		model.Ask
		Replaces string `json:"replaces"`
		Response string `json:"response"`
	}
	if p := decodeJSON(raw, &req); p != nil {
		writeProblem(w, p)
		return
	}
	ask := req.Ask
	if ask.Kind == "approval" && len(raw) > model.MaxApproval {
		problem(w, 413, "too_large", "an approval is at most 64 KiB, because all of it is signed")
		return
	}
	// The token says who asks, and the server makes the id.
	ask.HILP, ask.ID, ask.Agent, ask.Dedupe, ask.Assurance = "", ids.NewULID(), ag.ID, "", ""
	if p := ask.Validate2(s.now()); p != nil {
		writeProblem(w, p)
		return
	}
	var out created
	status := 200
	err := s.withTx(r.Context(), func(t *txn) error {
		var err error
		if ask.Principal, err = t.askingWhom(ag.ID, ask.Principal); err != nil {
			return err
		}
		st, err := t.settings(ask.Principal)
		if err != nil {
			return err
		}
		a, fresh, differs, err := t.ask2(&ask, req.Replaces, req.Response, st)
		if err != nil {
			return err
		}
		if fresh {
			status = 201
		} else {
			out.Differs = &differs
		}
		if a.Urgency == "critical" && !t.mayInterrupt(a.Principal, a.Agent) {
			no := false
			out.MayInterrupt = &no
		}
		out.View2, err = s.view2(t.ctx, t, a, false)
		return err
	})
	if !s.txError(w, err) {
		return
	}
	w.Header().Set("Location", "/agent/v1/asks/"+out.ID)
	writeJSON(w, status, out)
}

// open2 is every Ask of an agent that isn't closed and holds a key. A 2027-01
// Ask's dedupe counts as its key. The most urgent comes first, then the oldest.
func (t *txn) open2(agent, mode, key string) ([]*askRow, error) {
	return queryAsks(t.ctx, t, `agent = ? AND mode = ? AND (ask_key = ? OR dedupe = ?) AND state NOT IN ('resolved','expired','withdrawn')
		ORDER BY CASE urgency WHEN 'critical' THEN 0 WHEN 'normal' THEN 1 ELSE 2 END, created_at`, agent, mode, key, key)
}

// ask2 follows the order of agent-api.md, The key.
func (t *txn) ask2(ask *model.Ask, replaces, response string, st Settings) (a *askRow, fresh, differs bool, err error) {
	open, err := t.open2(ask.Agent, ask.Mode, ask.Key)
	if err != nil {
		return nil, false, false, err
	}
	live := open[:0]
	for _, o := range open {
		due, err := t.overdue(o)
		if err != nil {
			return nil, false, false, err
		}
		if due {
			if err := t.expire(o); err != nil {
				return nil, false, false, err
			}
			continue
		}
		live = append(live, o)
	}
	open = live

	if replaces != "" {
		old, err := loadAsk(t.ctx, t, replaces)
		if err != nil || old.Agent != ask.Agent {
			return nil, false, false, invalid("replaces is not an Ask of this agent")
		}
		if old.Principal != ask.Principal || old.Mode != ask.Mode || (old.Key != ask.Key && old.Dedupe != ask.Key) {
			return nil, false, false, invalid("replaces is for an Ask with the same key, mode and principal")
		}
		// One that is closed already leaves nothing to replace.
		if !model.Terminal(old.State) {
			if old.UsedAt != nil {
				return nil, false, false, t.s.withAsk(t.ctx, t, old, refuse(409, "used", "that Ask was used: resolve it"))
			}
			if old.State == model.Answered {
				last, err := latestResponse(t.ctx, t, old.ID)
				if err != nil {
					return nil, false, false, err
				}
				if last != nil && last.ID != response {
					return nil, false, false, t.s.withAsk(t.ctx, t, old, refuse(409, "answered", "there is an answer: read it, and send its id as response"))
				}
			}
			a, err := t.replace(old, ask, st)
			return a, true, false, err
		}
	}
	if len(open) == 0 {
		a, err := t.open(ask, "", st)
		return a, true, false, err
	}

	cur := open[0]
	higher := model.UrgencyRank(ask.Urgency) > model.UrgencyRank(cur.Urgency)
	v, err := t.s.view(t.ctx, t, cur, false, false)
	if err != nil {
		return nil, false, false, err
	}
	if cur.State == model.Answered {
		if higher && cur.Principal == ask.Principal && (cur.Kind == "notice" || cur.Kind == "alert") && v.Answer != nil && v.Answer.Type == "none" &&
			len(v.Responses) > 0 && v.Responses[len(v.Responses)-1].Outcome == "answered" {
			a, err := t.replace(cur, ask, st)
			return a, true, false, err
		}
		return nil, false, false, t.s.withAsk(t.ctx, t, cur, refuse(409, "answered", "this key has an answer waiting: act on it, then resolve it"))
	}
	if cur.Principal != ask.Principal || cur.Kind != ask.Kind || (ask.Kind == "approval" && (!cur.v2() || !model.SameAction(v.Action, ask.Action))) ||
		(ask.Kind != "approval" && !model.SameAnswer(v.Answer, ask.Answer)) {
		return nil, false, false, t.s.withAsk(t.ctx, t, cur, refuse(409, "key_in_use", "this key belongs to an open Ask of another kind, action or answer: replace it, or use another key"))
	}
	if !higher {
		return cur, false, !same(texts(&v.Ask), texts(ask)), nil
	}
	facts := ask.Facts
	if facts == nil {
		facts = []model.Fact{}
	}
	u := ask2Update{Title: &ask.Title, Detail: &ask.Detail, Facts: &facts, Recommendation: ask.Recommendation, Answer: ask.Answer, Urgency: &ask.Urgency}
	if ask.IfUnanswered != "" {
		u.IfUnanswered = &ask.IfUnanswered
	}
	if err := t.update2(cur, &v.Ask, "", "", u, true, st); err != nil {
		return nil, false, false, err
	}
	return cur, false, false, nil
}

// texts is what "differs" compares.
func texts(a *model.Ask) any { return []any{a.Title, a.Detail, someFacts(a.Facts), a.Recommendation} }

// readable is what raises the revision when it changes.
func readable(a *model.Ask) any {
	return []any{texts(a), a.Answer, a.Expires.UTC(), a.IfUnanswered}
}

func same(a, b any) bool {
	x, err1 := jcs.Marshal(a)
	y, err2 := jcs.Marshal(b)
	return err1 == nil && err2 == nil && string(x) == string(y)
}

// open records a new 2.0 Ask and releases or holds it. wish is a lasting
// answer that it takes over from the Ask it replaces.
func (t *txn) open(ask *model.Ask, wish string, st Settings) (*askRow, error) {
	prev, err := t.previous(ask)
	if err != nil {
		return nil, err
	}
	a := &askRow{ID: ask.ID, Agent: ask.Agent, Principal: ask.Principal, Kind: ask.Kind, Mode: ask.Mode, Topic: ask.Topic, Urgency: ask.Urgency,
		State: model.Submitted, NotBefore: ask.NotBefore, Expires: ask.Expires, Proto: model.Version2, Key: ask.Key, Always: wish, Previous: prev}
	if err := t.insert(a, ask); err != nil {
		return nil, err
	}
	if _, err := t.event(a, "", "created", ask.Agent, map[string]any{}, model.Submitted); err != nil {
		return nil, err
	}
	return a, t.deliver(a, st)
}

// insert stores a new Ask of either version.
func (t *txn) insert(a *askRow, ask *model.Ask) error {
	b, err := json.Marshal(ask)
	if err != nil {
		return err
	}
	a.Body, a.CreatedAt, a.UpdatedAt, a.Revision = string(b), t.now, t.now, 1
	if a.BodyHash == "" {
		a.BodyHash = bodyHash(b)
	}
	_, err = t.ExecContext(t.ctx, `INSERT INTO asks (id, agent, principal, body, body_hash, kind, mode, topic, urgency, assurance, dedupe, digest, state, not_before, expires,
		created_at, updated_at, proto, ask_key, always, previous, released_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		a.ID, a.Agent, a.Principal, a.Body, a.BodyHash, a.Kind, a.Mode, a.Topic, a.Urgency, a.Assurance, nullStr(a.Dedupe), nullStr(a.Digest),
		a.State, nullTS(a.NotBefore), ts(a.Expires), ts(t.now), ts(t.now), a.Proto, nullStr(a.Key), nullStr(a.Always), nullStr(a.Previous), nullTS(a.ReleasedAt))
	return err
}

// replace closes an Ask and opens another in its place, in one step. A lasting
// answer moves along.
func (t *txn) replace(old *askRow, ask *model.Ask, st Settings) (*askRow, error) {
	wish, prev := old.Always, old.State
	if err := t.setAlways(old, ""); err != nil {
		return nil, err
	}
	var err error
	if old.UsedAt != nil {
		// What was used is only ever resolved.
		_, err = t.event(old, "", old.name("resolve"), "server", Resolution{Result: "done", Text: "Something more urgent took its place"}, model.Resolved)
	} else {
		_, err = t.event(old, "", old.name("withdraw"), "server", Withdrawal{Reason: "Replaced by a newer one", SupersededBy: ask.ID}, model.Withdrawn)
	}
	if err != nil {
		return nil, err
	}
	if err := t.quieten(old); err != nil {
		return nil, err
	}
	if old.MergedInto == "" {
		if err := t.promote(old); err != nil {
			return nil, err
		}
	}
	if err := t.closedPush(old, prev); err != nil {
		return nil, err
	}
	return t.open(ask, wish, st)
}

// name is what an event is called in the log of an Ask of this version.
func (a *askRow) name(event string) string {
	if a.v2() {
		return event
	}
	return map[string]string{"update": "updated", "withdraw": "withdrawn", "resolve": "resolved"}[event]
}

func (t *txn) setAlways(a *askRow, wish string) error {
	a.Always = wish
	_, err := t.ExecContext(t.ctx, `UPDATE asks SET always = ? WHERE id = ?`, nullStr(wish), a.ID)
	return err
}

// previous says how the last closed Ask with this key ended, as JSON ("" when
// there was none).
func (t *txn) previous(ask *model.Ask) (string, error) {
	list, err := queryAsks(t.ctx, t, `agent = ? AND mode = ? AND principal = ? AND (ask_key = ? OR dedupe = ?) AND state IN ('resolved','expired','withdrawn')
		ORDER BY seq DESC LIMIT 1`, ask.Agent, ask.Mode, ask.Principal, ask.Key, ask.Key)
	if err != nil || len(list) == 0 {
		return "", err
	}
	o := list[0]
	v, err := t.s.view2(t.ctx, t, o, false)
	if err != nil {
		return "", err
	}
	p := map[string]any{"id": o.ID, "closed_as": closedAs(v), "outcome": nil, "value": nil, "note": nil, "always": nil, "at": o.UpdatedAt}
	if r := v.Response; r != nil {
		p["outcome"], p["value"], p["note"], p["at"] = r.Outcome, r.Value, r.Note, r.At
	}
	wish := o.Always
	if wish == "" && v.Resolution != nil && v.Resolution.Rule != nil {
		wish = v.Resolution.Rule.Wish
	}
	for i := len(v.Responses) - 1; wish == "" && i >= 0; i-- {
		wish = v.Responses[i].Always
		if o.Kind == "approval" {
			break // a changed answer took back what an earlier one said
		}
	}
	p["always"] = model.OrNull(wish)
	b, err := json.Marshal(p)
	return string(b), err
}

func closedAs(v *View2) string {
	if v.State == model.Withdrawn && v.Withdrawal != nil && v.Withdrawal.SupersededBy != "" {
		return "replaced"
	}
	return v.State
}

// ---- Reading ----

// agentList is how a scheduled run catches up: everything that isn't closed,
// with its latest answer.
func (s *Server) agentList(w http.ResponseWriter, r *http.Request, ag *agentCtx) {
	q := r.URL.Query()
	where, args := `agent = ?`, []any{ag.ID}
	switch q.Get("state") {
	case "", "open":
		where += ` AND state NOT IN ('resolved','expired','withdrawn')`
	case "all":
	default:
		problem(w, 400, "invalid", "state is open or all")
		return
	}
	if t := q.Get("topic"); t != "" {
		where += ` AND (topic = ? OR substr(topic, 1, length(?) + 1) = ? || '/')`
		args = append(args, t, t, t)
	}
	if k := q.Get("key"); k != "" {
		where += ` AND (ask_key = ? OR dedupe = ?)`
		args = append(args, k, k)
	}
	if v := q.Get("since"); v != "" {
		at, err := time.Parse(time.RFC3339, v)
		if err != nil {
			problem(w, 400, "invalid", "since is a time, such as 2026-12-08T03:00:00Z")
			return
		}
		where += ` AND updated_at >= ?`
		args = append(args, ts(at))
	}
	rows, err := queryAsks(r.Context(), s.db, where+` ORDER BY created_at`, args...)
	if err != nil {
		s.internal(w, err)
		return
	}
	out := []map[string]any{}
	for _, a := range rows {
		v, err := s.view2(r.Context(), s.db, a, false)
		if err != nil {
			s.internal(w, err)
			return
		}
		m := map[string]any{"id": v.ID, "key": v.Key, "principal": v.Principal, "topic": model.OrNull(v.Topic), "kind": v.Kind, "mode": v.Mode, "urgency": v.Urgency,
			"title": v.Title, "state": v.State, "revision": v.Revision, "made_under": v.MadeUnder, "expires": v.Expires, "released_at": v.ReleasedAt, "shown_at": v.ShownAt,
			"deferred_until": v.DeferredUntil, "always": v.Always, "used": v.Used, "created": v.Created, "updated": v.Updated, "response": nil}
		if v.Response != nil {
			short := *v.Response
			short.Signed, short.Proof = "", nil
			m["response"] = short
		}
		if v.FollowUp != nil {
			m["follow_up"] = map[string]any{"id": v.FollowUp.ID, "title": v.FollowUp.Title}
		}
		out = append(out, m)
	}
	writeJSON(w, 200, map[string]any{"asks": out})
}

func (s *Server) agentGetAsk2(w http.ResponseWriter, r *http.Request, ag *agentCtx) {
	a, err := loadAsk(r.Context(), s.db, r.PathValue("id"))
	if err != nil || a.Agent != ag.ID {
		problem(w, 404, "not_found", "no such Ask")
		return
	}
	v, err := s.view2(r.Context(), s.db, a, true)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, 200, v)
}

// agentTopic says whether an agent takes tasks in a topic.
func (s *Server) agentTopic(w http.ResponseWriter, r *http.Request, ag *agentCtx) {
	raw, p := readBody(w, r)
	if p != nil {
		writeProblem(w, p)
		return
	}
	var req struct {
		Tasks *bool `json:"tasks"`
	}
	if p := decodeJSON(raw, &req); p != nil {
		writeProblem(w, p)
		return
	}
	topic := r.PathValue("topic")
	if !model.ValidTopic(topic) || req.Tasks == nil {
		problem(w, 422, "invalid", "send {\"tasks\": true or false} to a topic of lower-case segments separated by /")
		return
	}
	err := s.withTx(r.Context(), func(t *txn) error {
		var res sql.Result
		var err error
		if *req.Tasks {
			res, err = t.ExecContext(t.ctx, `INSERT INTO agent_topics (agent, topic, created_at) VALUES (?,?,?) ON CONFLICT DO NOTHING`, ag.ID, topic, ts(t.now))
		} else {
			res, err = t.ExecContext(t.ctx, `DELETE FROM agent_topics WHERE agent = ? AND topic = ?`, ag.ID, topic)
		}
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		return t.tellPrincipals(ag.ID)
	})
	if s.txError(w, err) {
		writeJSON(w, 200, map[string]any{"topic": topic, "tasks": *req.Tasks})
	}
}

// tellPrincipals makes the apps of everyone who allows an agent fetch the list
// of agents again.
func (t *txn) tellPrincipals(agent string) error {
	rows, err := t.QueryContext(t.ctx, `SELECT principal FROM grants WHERE agent = ?`, agent)
	if err != nil {
		return err
	}
	var ps []string
	for rows.Next() {
		var p string
		rows.Scan(&p)
		ps = append(ps, p)
	}
	rows.Close()
	for _, p := range ps {
		if err := t.principalEvent(p, "agents", agent, map[string]any{"changed": agent}); err != nil {
			return err
		}
	}
	return nil
}

// agentKeys2 publishes a principal's passkeys, for a program that checks an
// approval itself against the key ids in its own configuration.
func (s *Server) agentKeys2(w http.ResponseWriter, r *http.Request, ag *agentCtx) {
	p := r.PathValue("principal")
	var n int
	s.db.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM grants WHERE principal = ? AND agent = ?`, p, ag.ID).Scan(&n)
	if n == 0 {
		problem(w, 404, "not_found", "no such principal for this agent")
		return
	}
	rows, err := s.db.QueryContext(r.Context(), `SELECT id, key_id, jwk, status, revoked_at FROM passkeys WHERE principal = ? AND status != 'pending' ORDER BY created_at`, p)
	if err != nil {
		s.internal(w, err)
		return
	}
	defer rows.Close()
	keys := []map[string]any{}
	for rows.Next() {
		var id, kid, jwk, status string
		var ra sql.NullString
		rows.Scan(&id, &kid, &jwk, &status, &ra)
		keys = append(keys, map[string]any{"key_id": kid, "credential_id": id, "jwk": json.RawMessage(jwk), "status": status, "revoked": optTS(ra)})
	}
	writeJSON(w, 200, map[string]any{"keys": keys})
}

// ---- Events ----

// ask2Update is what a 2.0 update may change.
type ask2Update struct {
	Title          *string               `json:"title,omitempty"`
	Detail         *string               `json:"detail,omitempty"`
	Facts          *[]model.Fact         `json:"facts,omitempty"`
	Recommendation *model.Recommendation `json:"recommendation,omitempty"`
	Answer         *model.AnswerSpec     `json:"answer,omitempty"`
	Urgency        *string               `json:"urgency,omitempty"`
	Expires        *time.Time            `json:"expires,omitempty"`
	NotBefore      *time.Time            `json:"not_before,omitempty"`
	IfUnanswered   *string               `json:"if_unanswered,omitempty"`
}

func (u ask2Update) apply(a *model.Ask) {
	askUpdate{Title: u.Title, Detail: u.Detail, Facts: u.Facts, Urgency: u.Urgency, Expires: u.Expires, NotBefore: u.NotBefore}.apply(a)
	if u.Recommendation != nil {
		a.Recommendation = u.Recommendation
	}
	if u.Answer != nil {
		a.Answer = u.Answer
	}
	if u.IfUnanswered != nil {
		a.IfUnanswered = *u.IfUnanswered
	}
}

type agentEvent2 struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	ask2Update
	Reason   string        `json:"reason"`
	Response string        `json:"response"`
	Action   *model.Action `json:"action"`
	Result   string        `json:"result"`
	Text     string        `json:"text"`
	Rule     *struct {
		Kept *bool  `json:"kept"`
		Text string `json:"text"`
	} `json:"rule"`
}

func (s *Server) agentPostEvent2(w http.ResponseWriter, r *http.Request, ag *agentCtx) {
	raw, p := readBody(w, r)
	if p != nil {
		writeProblem(w, p)
		return
	}
	var ev agentEvent2
	if p := decodeJSON(raw, &ev); p != nil {
		writeProblem(w, p)
		return
	}
	if !ids.ValidULID(ev.ID) {
		problem(w, 422, "invalid", "event id must be a ULID")
		return
	}
	hash := bodyHash(raw)
	var out struct {
		*View2
		Replayed bool `json:"replayed,omitempty"`
	}
	status := 201
	err := s.withTx(r.Context(), func(t *txn) error {
		a, err := loadAsk(t.ctx, t, r.PathValue("id"))
		if err != nil || a.Agent != ag.ID {
			return errNotFound
		}
		if prior, err := queryEvents(t.ctx, t, `id = ?`, ev.ID); err != nil {
			return err
		} else if len(prior) > 0 {
			if prior[0].Ask != a.ID || prior[0].Actor != ag.ID || prior[0].BodyHash != hash {
				return refuse(422, "idempotency_mismatch", "an event with this id exists with a different body")
			}
			status, out.Replayed = 200, true
			out.View2, err = s.view2(t.ctx, t, a, false)
			return err
		}
		if model.Terminal(a.State) {
			return refuse(409, "closed", "the Ask is "+a.State)
		}
		st, err := t.settings(a.Principal)
		if err != nil {
			return err
		}
		switch ev.Type {
		case "update":
			err = t.agentUpdate2(a, &ev, hash, st)
		case "follow_up":
			err = t.followUp2(a, &ev, hash, st)
		case "withdraw":
			err = t.withdraw2(a, &ev, hash)
		case "use":
			err = t.use2(a, &ev, hash)
		case "resolve":
			err = t.resolve2(a, &ev, hash, st)
		default:
			err = invalid("type is update, follow_up, withdraw, use or resolve")
		}
		if err != nil {
			return err
		}
		out.View2, err = s.view2(t.ctx, t, a, false)
		return err
	})
	if s.txError(w, err) {
		writeJSON(w, status, out)
	}
}

const legacyApproval = "an approval made under 2027-01 is finished the 2027-01 way: resolve it, or withdraw it and ask again"

func (t *txn) agentUpdate2(a *askRow, ev *agentEvent2, hash string, st Settings) error {
	switch {
	case a.Kind == "task":
		return refuse(409, "wrong_state", "a task is the person's own")
	case a.State == model.Answered:
		return refuse(409, "wrong_state", "the Ask is answered: resolve it, or send a follow_up")
	case !a.v2() && a.Kind == "approval":
		return refuse(409, "wrong_state", legacyApproval)
	case ev.Action != nil:
		return invalid("the action can't change: replace the Ask")
	case ev.ask2Update == ask2Update{}:
		return invalid("an update changes title, detail, facts, recommendation, answer, urgency, expires, not_before or if_unanswered")
	case a.State == model.InputRequired && (ev.Answer != nil || ev.Recommendation != nil) && a.Kind != "approval":
		return refuse(409, "wrong_state", "the first question was answered: its answer can't change")
	}
	v, err := t.s.view(t.ctx, t, a, false, false)
	if err != nil {
		return err
	}
	return t.update2(a, &v.Ask, ev.ID, hash, ev.ask2Update, false, st)
}

// update2 changes an Ask in place. now is the Ask as it stands. bump raises
// the revision even if nothing the person reads changed.
func (t *txn) update2(a *askRow, now *model.Ask, id, hash string, u ask2Update, bump bool, st Settings) error {
	was := *now
	next := *now
	u.apply(&next)
	if a.v2() {
		if next.Kind == "approval" && u.Answer != nil {
			return invalid("an approval has no answer: the app draws the approve button itself")
		}
		if p := next.Validate2(t.now); p != nil {
			return p
		}
		if b, _ := json.Marshal(next); next.Kind == "approval" && len(b) > model.MaxApproval {
			return refuse(413, "too_large", "an approval is at most 64 KiB, because all of it is signed")
		}
	} else if p := next.Validate(t.now); p != nil {
		return p
	}
	if _, err := t.eventOf(a, id, "update", a.Agent, u, "", hash); err != nil {
		return err
	}
	if _, err := t.ExecContext(t.ctx, `UPDATE asks SET urgency = ?, expires = ?, not_before = ? WHERE id = ?`,
		next.Urgency, ts(next.Expires), nullTS(next.NotBefore), a.ID); err != nil {
		return err
	}
	if bump || !same(readable(&was), readable(&next)) {
		if err := t.setRevision(a); err != nil {
			return err
		}
	}
	return t.updated(a, next.Urgency, next.Expires, next.NotBefore, st)
}

// updated follows an update: a held Ask may be due now, and one that is with
// the person may have become urgent.
func (t *txn) updated(a *askRow, urgency string, expires time.Time, notBefore *time.Time, st Settings) error {
	raised := model.UrgencyRank(urgency) > model.UrgencyRank(a.Urgency)
	a.Urgency, a.Expires, a.NotBefore = urgency, expires, notBefore
	if a.MergedInto != "" {
		return nil
	}
	if a.State == model.Submitted || a.State == model.Held {
		return t.deliver(a, st)
	}
	// "Later" may not outlast the Ask.
	if raised || (a.DeferredUntil != nil && !a.DeferredUntil.Before(a.Expires)) {
		if err := t.setDeferred(a, nil); err != nil {
			return err
		}
		return t.announce(a, st)
	}
	if a.Urgency != "critical" {
		if err := t.setRepeat(a, 0, false); err != nil {
			return err
		}
	}
	t.syncPush(a.Principal)
	return nil
}

func (t *txn) followUp2(a *askRow, ev *agentEvent2, hash string, st Settings) error {
	switch {
	case a.UsedAt != nil:
		return refuse(409, "used", "the answer was used: only resolve is possible")
	case !a.v2() && a.Kind == "approval":
		return refuse(409, "wrong_state", legacyApproval)
	case a.State != model.Answered:
		return refuse(409, "wrong_state", "a follow-up goes on an answered Ask")
	case !a.Expires.After(t.now):
		return refuse(409, "expired", "the Ask has expired: ask again, with replaces")
	}
	f := FollowUp{ID: ev.ID, Answer: ev.Answer, Recommendation: ev.Recommendation}
	if ev.Title != nil {
		f.Title = *ev.Title
	}
	if ev.Detail != nil {
		f.Detail = *ev.Detail
	}
	if ev.Facts != nil {
		f.Facts = *ev.Facts
	}
	if a.Kind == "approval" {
		last, err := latestResponse(t.ctx, t, a.ID)
		if err != nil {
			return err
		}
		if last != nil && last.Outcome == "declined" {
			return refuse(409, "wrong_state", "the person said no: anything else is a new Ask")
		}
		if f.Title != "" || f.Answer != nil || f.Recommendation != nil {
			return invalid("a follow-up on an approval carries only detail and facts: the decision stays the same")
		}
		if p := model.ValidateMore2(f.Detail, f.Facts); p != nil {
			return p
		}
	} else if p := model.ValidateFollowUp2(f.Title, f.Detail, f.Facts, f.Recommendation, &f.Answer); p != nil {
		return p
	}
	if a.MergedInto != "" {
		if _, err := t.ExecContext(t.ctx, `UPDATE asks SET merged_into = NULL WHERE id = ?`, a.ID); err != nil {
			return err
		}
		a.MergedInto = ""
	}
	if _, err := t.eventOf(a, ev.ID, "follow_up", a.Agent, f, model.InputRequired, hash); err != nil {
		return err
	}
	if err := t.setRevision(a); err != nil {
		return err
	}
	return t.announce(a, st)
}

func (t *txn) withdraw2(a *askRow, ev *agentEvent2, hash string) error {
	switch {
	case a.UsedAt != nil:
		return refuse(409, "used", "the answer was used: resolve it")
	case a.Kind == "task":
		return refuse(409, "wrong_state", "a task is the person's: resolve it, saying what you did or why not")
	case a.Always != "":
		return refuse(409, "wrong_state", "the person wants something to hold from now on: keep it, then resolve with rule")
	case utf8.RuneCountInString(ev.Reason) > 1000:
		return invalid("reason is at most 1000 characters")
	}
	prev := a.State
	if _, err := t.eventOf(a, ev.ID, "withdraw", a.Agent, Withdrawal{ID: ev.ID, Reason: ev.Reason}, model.Withdrawn, hash); err != nil {
		return err
	}
	if err := t.quieten(a); err != nil {
		return err
	}
	if a.MergedInto == "" {
		if err := t.promote(a); err != nil {
			return err
		}
	}
	return t.closedPush(a, prev)
}

// use2 spends an answer: everything is checked, and the answer marked, in one
// transaction, so that one approval lets exactly one run act.
func (t *txn) use2(a *askRow, ev *agentEvent2, hash string) error {
	switch {
	case !a.v2() && a.Kind == "approval":
		return refuse(409, "wrong_state", legacyApproval)
	case a.UsedAt != nil:
		return t.s.withAsk(t.ctx, t, a, refuse(409, "used", "this answer was already spent: don't act"))
	case a.Mode != "live":
		return refuse(409, "wrong_state", "a test Ask authorizes nothing")
	case a.State != model.Answered:
		return refuse(409, "wrong_state", "there is no answer to use: the Ask is "+a.State)
	}
	last, err := latestResponse(t.ctx, t, a.ID)
	if err != nil {
		return err
	}
	if last == nil {
		if a.Kind != "task" || ev.Response != "" {
			return invalid("response is not a response on this Ask")
		}
	} else {
		if ev.Response == "" {
			return invalid("use names the response it spends")
		}
		if ev.Response != last.ID {
			return t.s.withAsk(t.ctx, t, a, refuse(409, "wrong_state", "that isn't the latest answer"))
		}
		if a.Kind == "approval" {
			if err := t.checkApproved(a, last, ev.Action); err != nil {
				return err
			}
		} else if last.Outcome != "answered" && last.Outcome != "other" {
			return refuse(409, "wrong_state", "the answer is "+last.Outcome)
		}
	}
	return t.spend(a, ev.ID, func() error {
		_, err := t.eventOf(a, ev.ID, "use", a.Agent, map[string]any{"id": ev.ID, "response": model.OrNull(ev.Response), "action": ev.Action}, "", hash)
		return err
	})
}

// spend marks an answer used by an event.
func (t *txn) spend(a *askRow, event string, record func() error) error {
	res, err := t.ExecContext(t.ctx, `UPDATE asks SET used_at = ?, used_event = ? WHERE id = ? AND used_at IS NULL`, ts(t.now), event, a.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return refuse(409, "used", "this answer was already spent: don't act")
	}
	now := t.now
	a.UsedAt, a.UsedEvent = &now, event
	return record()
}

// checkApproved is what a use of an approval has to pass.
func (t *txn) checkApproved(a *askRow, r *model.Response, action *model.Action) error {
	if r.Outcome != "approved" {
		return refuse(409, "wrong_state", "the answer is "+r.Outcome)
	}
	if !a.Expires.After(t.now) {
		return refuse(409, "expired", "the approval has expired")
	}
	if r.Revision != a.Revision {
		return refuse(409, "changed", "the approval was for revision "+strconv.Itoa(r.Revision))
	}
	if ok, err := t.allowed(a.Principal, a.Agent); err != nil {
		return err
	} else if !ok {
		return refuse(403, "not_allowed", "the principal no longer allows this agent")
	}
	if action == nil {
		return invalid("use of an approval carries the action you are about to execute")
	}
	bad := func(d string) *model.Problem { return refuse(422, "bad_signature", d) }
	signed, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(r.Signed, "="))
	if err != nil || r.Proof == nil {
		return bad("the approval has no signature")
	}
	pk, err := loadPasskey(t.ctx, t, r.Proof.CredentialID)
	if err != nil || pk.Principal != a.Principal || pk.Status != "active" {
		return bad("the passkey that signed this was revoked")
	}
	// Its counter has moved on since, so only the signature is checked.
	if p := t.checkAssertion(pk, assertion(r.Proof), webauthn.Challenge(signed)); p != nil {
		return p
	}
	want, err := t.s.approvalOnRecord(t.ctx, t, a, r.ID, r.At.UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}
	if p := model.CheckApproval(r.Signed, want); p != nil {
		return p
	}
	got, err := model.ParseApproval(signed)
	if err != nil {
		return bad(err.Error())
	}
	if !model.SameAction(got.Action, action) {
		return invalid("this is not the action that was approved: don't act")
	}
	return nil
}

func assertion(p *model.Proof) webauthn.Assertion {
	return webauthn.Assertion{CredentialID: p.CredentialID, ClientDataJSON: p.ClientDataJSON, AuthenticatorData: p.AuthenticatorData, Signature: p.Signature}
}

func (t *txn) resolve2(a *askRow, ev *agentEvent2, hash string, st Settings) error {
	if strings.TrimSpace(ev.Text) == "" || utf8.RuneCountInString(ev.Text) > 4000 {
		return invalid("a resolution says what was done: text, 1 to 4000 characters")
	}
	if ev.Result == "" {
		ev.Result = "done"
	}
	if !model.In(ev.Result, []string{"done", "not_done", "partly_done"}) {
		return invalid("result is done, not_done or partly_done")
	}
	if ev.Response != "" {
		n := 0
		if err := t.QueryRowContext(t.ctx, `SELECT COUNT(*) FROM events WHERE ask = ? AND type = 'response' AND json_extract(body, '$.id') = ?`, a.ID, ev.Response).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return invalid("response is not a response on this Ask")
		}
	}
	if a.v2() && a.Kind == "approval" && a.UsedAt == nil && ev.Result != "not_done" {
		return refuse(409, "not_used", "this approval was never used: use it before you act, or resolve it as not_done")
	}
	res := Resolution{ID: ev.ID, Response: ev.Response, Result: ev.Result, Text: ev.Text}
	switch {
	case a.Always != "":
		if ev.Rule == nil || ev.Rule.Kept == nil {
			return invalid("the person wants something to hold from now on: say in rule whether your instructions keep it")
		}
		if strings.TrimSpace(ev.Rule.Text) == "" || utf8.RuneCountInString(ev.Rule.Text) > 1000 {
			return invalid("rule.text is 1 to 1000 characters: what your instructions now say, or why not")
		}
		res.Rule = &Rule{Kept: *ev.Rule.Kept, Text: ev.Rule.Text, Wish: a.Always}
	case ev.Rule != nil:
		return invalid("this Ask has nothing that should last, so it takes no rule")
	}
	last, err := latestResponse(t.ctx, t, a.ID)
	if err != nil {
		return err
	}
	prev := a.State
	record := func() error {
		_, err := t.eventOf(a, ev.ID, "resolve", a.Agent, res, model.Resolved, hash)
		return err
	}
	if a.UsedAt == nil && a.Kind != "approval" && prev == model.Answered {
		err = t.spend(a, ev.ID, record)
	} else {
		err = record()
	}
	if err != nil {
		return err
	}
	if err := t.setAlways(a, ""); err != nil {
		return err
	}
	if err := t.quieten(a); err != nil {
		return err
	}
	if a.MergedInto == "" {
		if err := t.promote(a); err != nil {
			return err
		}
	}
	switch {
	case res.Rule != nil && !res.Rule.Kept:
		return t.tell(a, st, "rule_not_kept")
	case a.v2() && a.Kind == "approval" && last != nil && last.Outcome == "approved" && prev == model.Answered && ev.Result != "done":
		return t.tell(a, st, "closed")
	}
	t.syncPush(a.Principal)
	return nil
}
