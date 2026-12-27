package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jld2015/wavio/internal/ids"
	"github.com/jld2015/wavio/internal/model"
)

type agentCtx struct {
	ID      string
	Name    string
	Version string // of the protocol, as this request speaks it
}

type agentHandler func(w http.ResponseWriter, r *http.Request, ag *agentCtx)

// agentAuth authenticates an agent by its bearer token (hag_...).
func (s *Server) agentAuth(h agentHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok, ok := bearer(r)
		if !ok || !strings.HasPrefix(tok, "hag_") {
			w.Header().Set("WWW-Authenticate", `Bearer realm="hilp-agent"`)
			problem(w, 401, "unauthorized", "send an agent token as Authorization: Bearer hag_...")
			return
		}
		var ag agentCtx
		var enabled bool
		var seen, version string
		err := s.db.QueryRowContext(r.Context(), `SELECT id, display_name, enabled, COALESCE(last_seen,''), COALESCE(version,'') FROM agents WHERE token_hash = ?`, ids.Hash(tok)).Scan(&ag.ID, &ag.Name, &enabled, &seen, &version)
		if err != nil || !enabled {
			w.Header().Set("WWW-Authenticate", `Bearer realm="hilp-agent", error="invalid_token"`)
			problem(w, 401, "unauthorized", "unknown or disabled agent token")
			return
		}
		ag.Version = r.Header.Get("HILP-Version")
		// An agent has moved to 2.0 once it has spoken it, and stays moved: one
		// token can serve several programs, which move one by one.
		if ag.Version == model.Version2 && version != model.Version2 {
			if err := s.withTx(r.Context(), func(t *txn) error {
				if _, err := t.ExecContext(t.ctx, `UPDATE agents SET last_seen = ?, version = ? WHERE id = ?`, ts(t.now), ag.Version, ag.ID); err != nil {
					return err
				}
				return t.tellPrincipals(ag.ID) // the app offers more for an agent that moved
			}); err != nil {
				s.internal(w, err)
				return
			}
		} else if now := s.now(); parseTS(seen).Before(now.Add(-time.Minute)) {
			s.db.ExecContext(r.Context(), `UPDATE agents SET last_seen = ? WHERE id = ?`, ts(now), ag.ID)
		}
		h(w, r, &ag)
	})
}

func bearer(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:]), true
	}
	return "", false
}

func (s *Server) agentMe(w http.ResponseWriter, r *http.Request, ag *agentCtx) {
	rows, err := s.db.QueryContext(r.Context(), `SELECT principal, may_interrupt FROM grants WHERE agent = ? AND allowed = 1 ORDER BY principal`, ag.ID)
	if err != nil {
		s.internal(w, err)
		return
	}
	defer rows.Close()
	ps := []string{}
	interrupts := true
	for rows.Next() {
		var p string
		var may bool
		rows.Scan(&p, &may)
		ps = append(ps, p)
		interrupts = interrupts && may
	}
	out := map[string]any{"id": ag.ID, "name": ag.Name, "operator": model.Operator(ag.ID), "principals": ps}
	if ag.Version == model.Version2 {
		out["may_interrupt"] = interrupts && len(ps) > 0
	}
	writeJSON(w, 200, out)
}

// agentPutAsk creates an Ask. PUT is idempotent by the Ask's id: the same
// body again returns the Ask; a different body under the same id is refused.
func (s *Server) agentPutAsk(w http.ResponseWriter, r *http.Request, ag *agentCtx) {
	raw, p := readBody(w, r)
	if p != nil {
		writeProblem(w, p)
		return
	}
	var ask model.Ask
	if p := decodeJSON(raw, &ask); p != nil {
		writeProblem(w, p)
		return
	}
	if ask.ID != r.PathValue("id") {
		problem(w, 422, "invalid", "the id in the path and the body differ")
		return
	}
	if ask.Agent != ag.ID {
		problem(w, 403, "forbidden", "agent must be the authenticated agent, "+ag.ID)
		return
	}
	now := s.now()
	hash := bodyHash(raw)

	var out *AskView
	status := 201
	err := s.withTx(r.Context(), func(t *txn) error {
		if existing, err := loadAsk(t.ctx, t, ask.ID); err == nil {
			if existing.Agent != ag.ID {
				return &model.Problem{Status: 409, Code: "conflict", Detail: "this id is taken"}
			}
			if existing.BodyHash != hash {
				return &model.Problem{Status: 422, Code: "idempotency_mismatch", Detail: "an Ask with this id exists with a different body"}
			}
			status = 200
			out, err = s.view(t.ctx, t, existing, false, false)
			return err
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if p := ask.Validate(now); p != nil {
			return p
		}
		var allowed int
		err := t.QueryRowContext(t.ctx, `SELECT allowed FROM grants WHERE principal = ? AND agent = ?`, ask.Principal, ag.ID).Scan(&allowed)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && allowed == 0) {
			return &model.Problem{Status: 403, Code: "not_allowed", Detail: "the principal has not allowed this agent to ask"}
		} else if err != nil {
			return err
		}
		st, err := t.settings(ask.Principal)
		if err != nil {
			return err
		}
		a := &askRow{ID: ask.ID, Agent: ag.ID, Principal: ask.Principal, BodyHash: hash, Kind: ask.Kind, Mode: ask.Mode,
			Topic: ask.Topic, Urgency: ask.Urgency, Assurance: ask.Assurance, Dedupe: ask.Dedupe, State: model.Submitted,
			NotBefore: ask.NotBefore, Expires: ask.Expires, Proto: model.Version}
		if ask.Action != nil {
			a.Digest = ask.Action.Digest
		}
		if err := t.insert(a, &ask); err != nil {
			return err
		}
		if _, err := t.event(a, "", "created", ag.ID, map[string]any{}, model.Submitted); err != nil {
			return err
		}
		merged, err := t.dedupe(a)
		if err != nil {
			return err
		}
		if !merged {
			if err := t.deliver(a, st); err != nil {
				return err
			}
		}
		out, err = s.view(t.ctx, t, a, false, false)
		return err
	})
	if !s.txError(w, err) {
		return
	}
	w.Header().Set("Location", "/agent/v1/asks/"+ask.ID)
	writeJSON(w, status, out)
}

// dedupe merges a new Ask into an open one with the same dedupe key, from
// the same operator, of the same kind and bound to the same action. One more
// urgent than the open one is never merged: it gets its own card and push. An
// approval is never merged into another agent's.
func (t *txn) dedupe(a *askRow) (bool, error) {
	if a.Dedupe == "" {
		return false, nil
	}
	cands, err := queryAsks(t.ctx, t, `principal = ? AND dedupe = ? AND merged_into IS NULL AND id != ? AND kind = ? AND mode = ? AND assurance = ?
		AND COALESCE(digest,'') = ? AND state IN ('submitted','held','delivered','seen') ORDER BY created_at`,
		a.Principal, a.Dedupe, a.ID, a.Kind, a.Mode, a.Assurance, a.Digest)
	if err != nil {
		return false, err
	}
	for _, c := range cands {
		if model.Operator(c.Agent) != model.Operator(a.Agent) || model.UrgencyRank(a.Urgency) > model.UrgencyRank(c.Urgency) ||
			(a.Kind == "approval" && c.Agent != a.Agent) {
			continue
		}
		if _, err := t.ExecContext(t.ctx, `UPDATE asks SET merged_into = ? WHERE id = ?`, c.ID, a.ID); err != nil {
			return false, err
		}
		a.MergedInto = c.ID
		if _, err := t.event(a, "", "merged", "server", map[string]any{"into": c.ID}, c.State); err != nil {
			return false, err
		}
		// The primary's card now also names this agent.
		if _, err := t.event(c, "", "also_for", "server", map[string]any{"agent": a.Agent, "ask": a.ID}, ""); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// txError writes a transaction's error; it reports whether there was none.
func (s *Server) txError(w http.ResponseWriter, err error) bool {
	if err == nil {
		return true
	}
	var p *model.Problem
	if errors.As(err, &p) {
		writeProblem(w, p)
	} else if errors.Is(err, errNotFound) || errors.Is(err, sql.ErrNoRows) {
		problem(w, 404, "not_found", "no such Ask")
	} else {
		s.internal(w, err)
	}
	return false
}

func (s *Server) agentGetAsk(w http.ResponseWriter, r *http.Request, ag *agentCtx) {
	a, err := loadAsk(r.Context(), s.db, r.PathValue("id"))
	if err != nil || a.Agent != ag.ID || a.v2() {
		problem(w, 404, "not_found", "no such Ask")
		return
	}
	v, err := s.view(r.Context(), s.db, a, true, false)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, 200, v)
}

// agentEvent is what an agent posts to change its Ask.
type agentEvent struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	// update
	askUpdate
	// follow_up
	Answer         *model.AnswerSpec     `json:"answer,omitempty"`
	Recommendation *model.Recommendation `json:"recommendation,omitempty"`
	// withdraw
	Reason       string `json:"reason,omitempty"`
	SupersededBy string `json:"superseded_by,omitempty"`
	// resolve
	Response string `json:"response,omitempty"`
	Result   string `json:"result,omitempty"`
	Text     string `json:"text,omitempty"`
}

func (s *Server) agentPostEvent(w http.ResponseWriter, r *http.Request, ag *agentCtx) {
	raw, p := readBody(w, r)
	if p != nil {
		writeProblem(w, p)
		return
	}
	var ev agentEvent
	if p := decodeJSON(raw, &ev); p != nil {
		writeProblem(w, p)
		return
	}
	if !ids.ValidULID(ev.ID) {
		problem(w, 422, "invalid", "event id must be a ULID")
		return
	}
	var out *AskView
	status := 201
	err := s.withTx(r.Context(), func(t *txn) error {
		a, err := loadAsk(t.ctx, t, r.PathValue("id"))
		if err != nil || a.Agent != ag.ID || a.v2() {
			return errNotFound
		}
		// Idempotent by event id.
		if prior, err := queryEvents(t.ctx, t, `id = ?`, ev.ID); err != nil {
			return err
		} else if len(prior) > 0 {
			if prior[0].Ask != a.ID || prior[0].Actor != ag.ID || prior[0].BodyHash != bodyHash(eventBody(&ev)) {
				return &model.Problem{Status: 422, Code: "idempotency_mismatch", Detail: "an event with this id exists with a different body"}
			}
			status = 200
			out, err = s.view(t.ctx, t, a, true, false)
			return err
		}
		if model.Terminal(a.State) {
			return &model.Problem{Status: 409, Code: "closed", Detail: "the Ask is " + a.State}
		}
		st, err := t.settings(a.Principal)
		if err != nil {
			return err
		}
		switch ev.Type {
		case "update":
			if err := t.applyUpdate(a, &ev, st); err != nil {
				return err
			}
		case "follow_up":
			if a.State != model.Answered {
				return &model.Problem{Status: 409, Code: "wrong_state", Detail: "a follow-up goes on an answered Ask"}
			}
			if ev.Title == nil || strings.TrimSpace(*ev.Title) == "" || ev.Answer == nil {
				return &model.Problem{Status: 422, Code: "invalid", Detail: "a follow-up needs title and answer"}
			}
			probe := model.Ask{HILP: model.Version, ID: a.ID, Principal: a.Principal, Kind: "question", Mode: a.Mode, Title: *ev.Title,
				Answer: ev.Answer, Recommendation: ev.Recommendation, Expires: a.Expires, Urgency: a.Urgency}
			if ev.Recommendation == nil {
				probe.Kind = "notice"
			}
			if ev.Detail != nil {
				probe.Detail = *ev.Detail
			}
			if ev.Facts != nil {
				probe.Facts = *ev.Facts
			}
			if p := probe.Validate(t.now); p != nil {
				return p
			}
			if a.MergedInto != "" {
				// The person sees and answers only a primary: a follow-up on a
				// merged Ask becomes its own card.
				if _, err := t.ExecContext(t.ctx, `UPDATE asks SET merged_into = NULL WHERE id = ?`, a.ID); err != nil {
					return err
				}
				a.MergedInto = ""
			}
			fu := FollowUp{ID: ev.ID, Title: *ev.Title, Answer: ev.Answer, Recommendation: ev.Recommendation}
			if ev.Detail != nil {
				fu.Detail = *ev.Detail
			}
			if ev.Facts != nil {
				fu.Facts = *ev.Facts
			}
			if _, err := t.event(a, ev.ID, "follow_up", ag.ID, fu, model.InputRequired); err != nil {
				return err
			}
			if err := t.setRevision(a); err != nil {
				return err
			}
			if err := t.announce(a, st); err != nil {
				return err
			}
		case "withdraw":
			if utf8.RuneCountInString(ev.Reason) > 1000 {
				return &model.Problem{Status: 422, Code: "invalid", Detail: "reason is at most 1000 characters"}
			}
			if ev.SupersededBy != "" && !ids.ValidULID(ev.SupersededBy) {
				return &model.Problem{Status: 422, Code: "invalid", Detail: "superseded_by is an Ask id"}
			}
			prev := a.State
			if _, err := t.event(a, ev.ID, "withdrawn", ag.ID, Withdrawal{ID: ev.ID, Reason: ev.Reason, SupersededBy: ev.SupersededBy}, model.Withdrawn); err != nil {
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
			if err := t.closedPush(a, prev); err != nil {
				return err
			}
		case "resolve":
			if strings.TrimSpace(ev.Text) == "" || utf8.RuneCountInString(ev.Text) > 4000 {
				return &model.Problem{Status: 422, Code: "invalid", Detail: "a resolution says what was done: text, 1 to 4000 characters"}
			}
			if ev.Result == "" {
				ev.Result = "done"
			}
			if !model.In(ev.Result, []string{"done", "not_done", "partly_done"}) {
				return &model.Problem{Status: 422, Code: "invalid", Detail: "result is done, not_done or partly_done"}
			}
			if ev.Response != "" {
				n := 0
				t.QueryRowContext(t.ctx, `SELECT COUNT(*) FROM events WHERE ask = ? AND type = 'response' AND json_extract(body, '$.id') = ?`, a.ID, ev.Response).Scan(&n)
				if n == 0 {
					return &model.Problem{Status: 422, Code: "invalid", Detail: "response is not a Response on this Ask"}
				}
			}
			if _, err := t.event(a, ev.ID, "resolved", ag.ID, Resolution{ID: ev.ID, Response: ev.Response, Result: ev.Result, Text: ev.Text}, model.Resolved); err != nil {
				return err
			}
			if err := t.quieten(a); err != nil {
				return err
			}
			if a.MergedInto == "" {
				// Resolved before it was answered: the Asks merged into it
				// still need the person.
				if err := t.promote(a); err != nil {
					return err
				}
			}
			t.syncPush(a.Principal)
		default:
			return &model.Problem{Status: 422, Code: "invalid", Detail: "type is update, follow_up, withdraw or resolve"}
		}
		out, err = s.view(t.ctx, t, a, true, false)
		return err
	})
	if !s.txError(w, err) {
		return
	}
	writeJSON(w, status, out)
}

// eventBody is the canonical body an agent event is stored under, for the
// idempotency comparison; it must match what each branch stores.
func eventBody(ev *agentEvent) []byte {
	var v any
	switch ev.Type {
	case "update":
		v = ev.askUpdate
	case "follow_up":
		fu := FollowUp{ID: ev.ID, Answer: ev.Answer, Recommendation: ev.Recommendation}
		if ev.Title != nil {
			fu.Title = *ev.Title
		}
		if ev.Detail != nil {
			fu.Detail = *ev.Detail
		}
		if ev.Facts != nil {
			fu.Facts = *ev.Facts
		}
		v = fu
	case "withdraw":
		v = Withdrawal{ID: ev.ID, Reason: ev.Reason, SupersededBy: ev.SupersededBy}
	case "resolve":
		res := ev.Result
		if res == "" {
			res = "done"
		}
		v = Resolution{ID: ev.ID, Response: ev.Response, Result: res, Text: ev.Text}
	}
	b, _ := json.Marshal(v)
	return b
}

func (t *txn) applyUpdate(a *askRow, ev *agentEvent, st Settings) error {
	if a.State == model.Answered {
		return &model.Problem{Status: 409, Code: "wrong_state", Detail: "the Ask is answered; resolve it or send a follow-up"}
	}
	u := ev.askUpdate
	if u == (askUpdate{}) {
		return &model.Problem{Status: 422, Code: "invalid", Detail: "an update changes title, detail, facts, urgency, expires or not_before"}
	}
	// Check the result as a whole, earlier updates included, with the same
	// rules as a new Ask.
	v, err := t.s.view(t.ctx, t, a, false, false)
	if err != nil {
		return err
	}
	ask := v.Ask
	u.apply(&ask)
	if p := ask.Validate(t.now); p != nil {
		return p
	}
	if _, err := t.event(a, ev.ID, "updated", a.Agent, u, ""); err != nil {
		return err
	}
	if _, err := t.ExecContext(t.ctx, `UPDATE asks SET urgency = ?, expires = ?, not_before = ? WHERE id = ?`,
		ask.Urgency, ts(ask.Expires), nullTS(ask.NotBefore), a.ID); err != nil {
		return err
	}
	if u.Title != nil || u.Detail != nil || u.Facts != nil || u.Expires != nil {
		if err := t.setRevision(a); err != nil {
			return err
		}
	}
	return t.updated(a, ask.Urgency, ask.Expires, ask.NotBefore, st)
}

// setRevision counts a change to what the person reads or answers.
func (t *txn) setRevision(a *askRow) error {
	a.Revision++
	_, err := t.ExecContext(t.ctx, `UPDATE asks SET revision = ? WHERE id = ?`, a.Revision, a.ID)
	return err
}

// agentChanges is the sync call: every event on this agent's Asks after the
// cursor, oldest first. With timeout, it waits up to that many seconds.
func (s *Server) agentChanges(w http.ResponseWriter, r *http.Request, ag *agentCtx) {
	since, ok := parseCursor(r.URL.Query().Get("since"))
	if !ok {
		problem(w, 400, "bad_cursor", "since is a cursor from an earlier response, or empty")
		return
	}
	limit := clampInt(r.URL.Query().Get("limit"), 100, 1, 1000)
	timeout := clampInt(r.URL.Query().Get("timeout"), 0, 0, 60)
	deadline := time.Now().Add(time.Duration(timeout) * time.Second)
	for {
		wake := s.waiters.wait("a:" + ag.ID)
		// A 2027-01 program can't read an Ask made under 2.0.
		evs, err := queryEvents(r.Context(), s.db, `agent = ? AND ask IS NOT NULL AND seq > ?
			AND (? OR ask IN (SELECT id FROM asks WHERE agent = ? AND proto = ?)) ORDER BY seq LIMIT ?`, ag.ID, since, ag.Version == model.Version2, ag.ID, model.Version, limit+1)
		if err != nil {
			s.internal(w, err)
			return
		}
		if len(evs) > 0 || timeout == 0 || !waitFor(r.Context(), wake, deadline) {
			more := len(evs) > limit
			if more {
				evs = evs[:limit]
			}
			cursor := since
			if len(evs) > 0 {
				cursor = evs[len(evs)-1].Seq
			}
			if evs == nil {
				evs = []*eventRow{}
			}
			if ag.Version == model.Version2 {
				out, err := s.events2(r.Context(), s.db, evs)
				if err != nil {
					s.internal(w, err)
					return
				}
				writeJSON(w, 200, map[string]any{"cursor": strconv.FormatInt(cursor, 10), "more": more, "events": out})
				return
			}
			writeJSON(w, 200, map[string]any{"cursor": strconv.FormatInt(cursor, 10), "more": more, "events": evs})
			return
		}
	}
}

func waitFor(ctx context.Context, wake <-chan struct{}, deadline time.Time) bool {
	d := time.Until(deadline)
	if d <= 0 {
		return false
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-wake:
		return true
	case <-t.C:
		return false
	case <-ctx.Done():
		return false
	}
}

func parseCursor(s string) (int64, bool) {
	if s == "" {
		return 0, true
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n >= 0
}

func clampInt(s string, def, min, max int) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	if n < min {
		return min
	}
	if n > max {
		return max
	}
	return n
}

// agentPolicies returns the standing rules principals set for this agent.
func (s *Server) agentPolicies(w http.ResponseWriter, r *http.Request, ag *agentCtx) {
	q := `SELECT id, principal, topic, text, response, created_at FROM policies WHERE agent = ? AND revoked_at IS NULL`
	args := []any{ag.ID}
	if p := r.URL.Query().Get("principal"); p != "" {
		q += ` AND principal = ?`
		args = append(args, p)
	}
	if t := r.URL.Query().Get("topic"); t != "" {
		// A literal prefix match: LIKE would treat "_" in a topic as a wildcard.
		q += ` AND (topic = '' OR topic = ? OR substr(?, 1, length(topic) + 1) = topic || '/')`
		args = append(args, t, t)
	}
	rows, err := s.db.QueryContext(r.Context(), q+` ORDER BY created_at`, args...)
	if err != nil {
		s.internal(w, err)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, p, topic, text, resp, at string
		rows.Scan(&id, &p, &topic, &text, &resp, &at)
		out = append(out, map[string]any{"id": id, "principal": p, "topic": topic, "text": text, "response": resp, "created": parseTS(at)})
	}
	writeJSON(w, 200, map[string]any{"policies": out})
}

// agentKeys publishes a principal's device keys, so an agent (or the system
// that executes an approved action) can verify A2 signatures itself.
func (s *Server) agentKeys(w http.ResponseWriter, r *http.Request, ag *agentCtx) {
	p := r.PathValue("principal")
	var n int
	s.db.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM grants WHERE principal = ? AND agent = ?`, p, ag.ID).Scan(&n)
	if n == 0 {
		problem(w, 404, "not_found", "no such principal for this agent")
		return
	}
	rows, err := s.db.QueryContext(r.Context(), `SELECT id, name, jwk, key_id, status, verified_at, revoked_at FROM devices WHERE principal = ? AND key_id IS NOT NULL AND status != 'pending' ORDER BY created_at`, p)
	if err != nil {
		s.internal(w, err)
		return
	}
	defer rows.Close()
	keys := []map[string]any{}
	for rows.Next() {
		var id, name, jwk, kid, status string
		var va, ra sql.NullString
		rows.Scan(&id, &name, &jwk, &kid, &status, &va, &ra)
		k := map[string]any{"type": "device-key", "key_id": kid, "device": id, "device_name": name, "jwk": json.RawMessage(jwk), "status": status}
		if va.Valid {
			k["verified"] = parseTS(va.String)
		}
		if ra.Valid {
			k["revoked"] = parseTS(ra.String)
		}
		keys = append(keys, k)
	}
	rows.Close()
	prows, err := s.db.QueryContext(r.Context(), `SELECT id, key_id, device, name, jwk, status, activated_at, revoked_at FROM passkeys WHERE principal = ? AND status != 'pending' ORDER BY created_at`, p)
	if err != nil {
		s.internal(w, err)
		return
	}
	defer prows.Close()
	rp := s.rp()
	for prows.Next() {
		var id, kid, dev, name, jwk, status string
		var aa, ra sql.NullString
		prows.Scan(&id, &kid, &dev, &name, &jwk, &status, &aa, &ra)
		status = map[string]string{"active": "verified"}[status] + map[string]string{"revoked": "revoked"}[status]
		k := map[string]any{"type": "webauthn", "key_id": kid, "credential_id": id, "device": dev, "device_name": name, "jwk": json.RawMessage(jwk),
			"status": status, "rp_id": rp.ID, "origin": rp.Origin}
		if aa.Valid {
			k["verified"] = parseTS(aa.String)
		}
		if ra.Valid {
			k["revoked"] = parseTS(ra.String)
		}
		keys = append(keys, k)
	}
	writeJSON(w, 200, map[string]any{"principal": p, "keys": keys})
}
