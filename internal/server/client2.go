package server

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jld2015/wavio/internal/ids"
	"github.com/jld2015/wavio/internal/model"
)

// The HILP 2.0 Client API where it differs from 2027-01
// (docs/spec/2.0/client-api.md).

// clientView is an Ask as the app's version of the protocol shows it.
func (s *Server) clientView(ctx context.Context, q queryer, c *clientCtx, a *askRow, withLog bool) (any, error) {
	if c.Version != model.Version2 {
		return s.view(ctx, q, a, withLog, true)
	}
	v, err := s.view2(ctx, q, a, withLog)
	if err != nil || a.v2() || a.Kind != "approval" {
		return v, err
	}
	// An approval made under 2027-01 is shown, signed and sent that way, so
	// its answers stay as they were given.
	old, err := s.view(ctx, q, a, false, true)
	return struct {
		*View2
		Response  any `json:"response"`
		Responses any `json:"responses"`
	}{v, lastOrNil(old.Responses), old.Responses}, err
}

func lastOrNil(rs []model.Response) any {
	if len(rs) == 0 {
		return nil
	}
	return rs[len(rs)-1]
}

// clientRespond2 records a 2.0 response. PUT is idempotent by the response id,
// so an app can queue an answer offline and send the same bytes until it lands.
func (s *Server) clientRespond2(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	raw, p := readBody(w, r)
	if p != nil {
		writeProblem(w, p)
		return
	}
	id, rid := r.PathValue("id"), r.PathValue("rid")
	a, err := s.clientAsk(r.Context(), s.db, c, id)
	if !s.txError(w, err) {
		return
	}
	if !a.v2() && a.Kind == "approval" {
		s.respondLegacy(w, r, c, raw)
		return
	}
	// The app's own fields: what the server fills in is never taken from it.
	var req struct {
		Outcome  string          `json:"outcome"`
		Revision int             `json:"revision"`
		Value    json.RawMessage `json:"value"`
		Note     *string         `json:"note"`
		Until    *time.Time      `json:"until"`
		Always   *string         `json:"always"`
		Replaces string          `json:"replaces"`
		Signed   string          `json:"signed"`
		Proof    *model.Proof    `json:"proof"`
		At       time.Time       `json:"at"`
	}
	if p := decodeJSON(raw, &req); p != nil {
		writeProblem(w, p)
		return
	}
	resp := model.Response{ID: rid, Ask: id, Outcome: req.Outcome, Revision: req.Revision, Value: req.Value, Until: req.Until, Replaces: req.Replaces,
		Signed: req.Signed, Proof: req.Proof, At: req.At.UTC()}
	if req.Note != nil {
		resp.Note = *req.Note
	}
	if req.Always != nil {
		resp.Always = *req.Always
	}
	hash := bodyHash(raw)
	var out any
	status := 201
	err = s.withTx(r.Context(), func(t *txn) error {
		a, err := s.clientAsk(t.ctx, t, c, id)
		if err != nil {
			return err
		}
		if prior, err := queryEvents(t.ctx, t, `id = ?`, rid); err != nil {
			return err
		} else if len(prior) > 0 {
			if prior[0].Ask != a.ID || prior[0].Type != "response" || prior[0].BodyHash != hash {
				return refuse(422, "idempotency_mismatch", "a response with this id exists with a different body")
			}
			status = 200
			out, err = s.clientView(t.ctx, t, c, a, false)
			return err
		}
		if err := t.respond2(c, a, &resp, hash); err != nil {
			return err
		}
		out, err = s.clientView(t.ctx, t, c, a, false)
		return err
	})
	if s.txError(w, err) {
		writeJSON(w, status, out)
	}
}

func (t *txn) respond2(c *clientCtx, a *askRow, r *model.Response, hash string) error {
	approval := a.Kind == "approval"
	switch {
	case a.State == model.Expired:
		return t.refuseToApp(c, a, "expired", "the Ask has expired")
	case model.Terminal(a.State):
		return t.refuseToApp(c, a, "closed", "the Ask is "+a.State)
	case a.UsedAt != nil:
		return t.refuseToApp(c, a, "used", "the agent has used the answer already")
	case !a.Expires.After(t.now) && (approval || a.State != model.Answered):
		return t.refuseToApp(c, a, "expired", "the Ask has expired")
	}
	if a.State == model.Answered {
		if !approval {
			return t.refuseToApp(c, a, "already_answered", "there is an answer already")
		}
		last, err := latestResponse(t.ctx, t, a.ID)
		if err != nil {
			return err
		}
		// A no always counts, even from a phone that missed the last answer.
		if last != nil && r.Outcome != "declined" && r.Replaces != last.ID {
			return t.refuseToApp(c, a, "already_answered", "there is an answer already: name it in replaces to change it")
		}
	}
	if r.Revision != a.Revision && r.Revision > 0 && !model.In(r.Outcome, []string{"declined", "question", "deferred"}) {
		return t.refuseToApp(c, a, "changed", "the Ask changed after it was on the screen")
	}
	v, err := t.s.view(t.ctx, t, a, false, true)
	if err != nil {
		return err
	}
	spec := v.Answer
	if a.State == model.InputRequired && v.FollowUp != nil {
		r.FollowUp = v.FollowUp.ID
		if !approval {
			spec = v.FollowUp.Answer
		}
	}
	if spec == nil {
		spec = &model.AnswerSpec{Type: "text"}
	}
	if !a.v2() {
		if r.Revision < 1 {
			return invalid("revision is required: the one that was on the screen")
		}
		if p := model.ToLegacy(r); p != nil {
			return p
		}
		return t.recordLegacy(c, a, &v.Ask, spec, r, hash)
	}
	if p := model.ValidateResponse2(r, a.Kind, a.Mode, spec, t.now, a.Expires); p != nil {
		return p
	}
	if r.Outcome == "approved" {
		if r.Signed == "" || r.Proof == nil {
			return refuse(422, "signature_required", "a yes is signed with a passkey")
		}
		b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(r.Signed, "="))
		if err != nil {
			return refuse(422, "bad_signature", "signed is the signed bytes in base64url")
		}
		pk, p := t.verifyPasskey(c.Principal, assertion(r.Proof), b)
		if p != nil {
			return p
		}
		want, err := t.s.approvalOnRecord(t.ctx, t, a, r.ID, r.At.Format(time.RFC3339))
		if err != nil {
			return err
		}
		if p := model.CheckApproval(r.Signed, want); p != nil {
			return p
		}
		r.Proof.Type, r.Proof.KeyID = "webauthn", pk.KeyID
	}
	if approval || r.Always != "" {
		// Changing an answer on an approval takes back what the last one said.
		if err := t.setAlways(a, r.Always); err != nil {
			return err
		}
	}
	return t.record(c, a, r, hash)
}

// refuseToApp says why an answer doesn't count, with the Ask as it is now.
func (t *txn) refuseToApp(c *clientCtx, a *askRow, code, detail string) error {
	v, err := t.s.clientView(t.ctx, t, c, a, false)
	if err != nil {
		return err
	}
	p := refuse(409, code, detail)
	p.Extra = map[string]any{"ask": v}
	return p
}

// record adds a checked response to an Ask. "Later" leaves the Ask open and
// brings it back at its time; anything else is an answer.
func (t *txn) record(c *clientCtx, a *askRow, r *model.Response, hash string) error {
	r.By, r.Via, r.Device, r.Received = c.Principal, c.ClientID, c.Device, t.now
	next, until := model.Answered, (*time.Time)(nil)
	if r.Outcome == "deferred" {
		next, until = model.Seen, r.Until
		if a.State == model.InputRequired {
			next = a.State
		}
		if until == nil {
			var v struct{ Until time.Time }
			json.Unmarshal(r.Value, &v)
			until = &v.Until
		}
	}
	if _, err := t.eventOf(a, r.ID, "response", c.Principal, r, next, hash); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return refuse(409, "conflict", "this response id is taken")
		}
		return err
	}
	if err := t.quieten(a); err != nil {
		return err
	}
	if err := t.setDeferred(a, until); err != nil {
		return err
	}
	t.syncPush(a.Principal)
	return nil
}

// ---- Tasks ----

// clientPutTask lets the person start: an Ask that is the agent's turn from the
// first moment.
func (s *Server) clientPutTask(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	raw, p := readBody(w, r)
	if p != nil {
		writeProblem(w, p)
		return
	}
	var req struct {
		Agent  string `json:"agent"`
		Topic  string `json:"topic"`
		Title  string `json:"title"`
		Detail string `json:"detail"`
		Always string `json:"always"`
	}
	if p := decodeJSON(raw, &req); p != nil {
		writeProblem(w, p)
		return
	}
	id := r.PathValue("id")
	switch {
	case !ids.ValidULID(id):
		p = invalid("a task's id is a ULID")
	case strings.TrimSpace(req.Title) == "" || utf8.RuneCountInString(req.Title) > 200 || strings.ContainsAny(req.Title, "\r\n"):
		p = invalid("title is required, one line of at most 200 characters")
	case utf8.RuneCountInString(req.Detail) > 20000:
		p = invalid("detail is at most 20000 characters")
	case req.Always != "" && (strings.TrimSpace(req.Always) == "" || utf8.RuneCountInString(req.Always) > 1000):
		p = invalid("always is 1 to 1000 characters")
	case req.Topic != "" && !model.ValidTopic(req.Topic):
		p = invalid("topic must be lower-case segments separated by /")
	}
	if p != nil {
		writeProblem(w, p)
		return
	}
	hash := bodyHash(raw)
	var out any
	status := 201
	err := s.withTx(r.Context(), func(t *txn) error {
		if a, err := loadAsk(t.ctx, t, id); err == nil {
			if a.Principal != c.Principal || a.Kind != "task" || a.BodyHash != hash {
				return refuse(422, "idempotency_mismatch", "this id is taken by something else")
			}
			status = 200
			out, err = s.clientView(t.ctx, t, c, a, false)
			return err
		} else if err != sql.ErrNoRows {
			return err
		}
		var enabled bool
		var version string
		if ok, err := t.allowed(c.Principal, req.Agent); err != nil {
			return err
		} else if !ok {
			return refuse(403, "not_allowed", "you have not allowed this agent")
		}
		if err := t.QueryRowContext(t.ctx, `SELECT enabled, COALESCE(version,'') FROM agents WHERE id = ?`, req.Agent).Scan(&enabled, &version); err != nil {
			return err
		}
		if !enabled || version != model.Version2 {
			return refuse(409, "wrong_state", "this agent takes no tasks yet")
		}
		if req.Always == "" {
			var n int
			if err := t.QueryRowContext(t.ctx, `SELECT COUNT(*) FROM agent_topics WHERE agent = ? AND topic = ?`, req.Agent, req.Topic).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return invalid("this agent takes no tasks in that topic")
			}
		}
		ask := &model.Ask{ID: id, Agent: req.Agent, Principal: c.Principal, Topic: req.Topic, Kind: "task", Mode: "live", Title: req.Title,
			Detail: req.Detail, Urgency: "normal", Expires: model.Never}
		a := &askRow{ID: id, Agent: req.Agent, Principal: c.Principal, Kind: "task", Mode: "live", Topic: req.Topic, Urgency: "normal", BodyHash: hash,
			State: model.Answered, Expires: model.Never, Proto: model.Version2, Always: req.Always, ReleasedAt: &t.now}
		if err := t.insert(a, ask); err != nil {
			return err
		}
		if _, err := t.event(a, "", "created", c.Principal, map[string]any{"device": c.Device}, model.Answered); err != nil {
			return err
		}
		var err error
		out, err = s.clientView(t.ctx, t, c, a, false)
		return err
	})
	if s.txError(w, err) {
		writeJSON(w, status, out)
	}
}

func (s *Server) clientCancelTask(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	err := s.withTx(r.Context(), func(t *txn) error {
		a, err := s.clientAsk(t.ctx, t, c, r.PathValue("id"))
		if err != nil {
			return err
		}
		switch {
		case a.Kind != "task":
			return refuse(404, "not_found", "no such task")
		case a.State == model.Withdrawn:
			return nil // cancelled already
		case a.UsedAt != nil:
			return t.refuseToApp(c, a, "used", "the agent has taken this on already")
		case model.Terminal(a.State):
			return t.refuseToApp(c, a, "closed", "the task is "+a.State)
		}
		if _, err := t.event(a, "", "withdraw", c.Principal, Withdrawal{Reason: "Cancelled by the person who asked"}, model.Withdrawn); err != nil {
			return err
		}
		if err := t.setAlways(a, ""); err != nil {
			return err
		}
		return t.quieten(a)
	})
	if s.txError(w, err) {
		w.WriteHeader(204)
	}
}

// ---- Settings and agents ----

// settings2 is what 2.0 lets the person set. The rest of Settings stays as it
// is for the 2027-01 agents and apps it still serves.
type settings2 struct {
	Timezone      string      `json:"timezone"`
	QuietHours    *QuietHours `json:"quiet_hours"`
	ReminderHours int         `json:"reminder_hours"`
	LockScreen    string      `json:"lock_screen"`
}

func (st Settings) as2() settings2 {
	return settings2{st.Timezone, st.QuietHours, st.ReminderHours, st.LockScreen}
}

func (s *Server) clientPutSettings2(w http.ResponseWriter, r *http.Request, c *clientCtx) {
	raw, p := readBody(w, r)
	if p != nil {
		writeProblem(w, p)
		return
	}
	var in settings2
	if p := decodeJSON(raw, &in); p != nil {
		writeProblem(w, p)
		return
	}
	err := s.withTx(r.Context(), func(t *txn) error {
		st, err := t.settings(c.Principal)
		if err != nil {
			return err
		}
		st.Timezone, st.QuietHours, st.ReminderHours, st.LockScreen = in.Timezone, in.QuietHours, in.ReminderHours, in.LockScreen
		if err := st.validate(); err != nil {
			return invalid(err.Error())
		}
		b, _ := json.Marshal(st)
		if _, err := t.ExecContext(t.ctx, `UPDATE principals SET settings = ? WHERE id = ?`, string(b), c.Principal); err != nil {
			return err
		}
		return t.principalEvent(c.Principal, "settings", c.Device, map[string]any{})
	})
	if s.txError(w, err) {
		writeJSON(w, 200, in)
	}
}

// agent2 is an agent as a 2.0 app lists it. Version is the protocol it last
// moved to: one still on 2027-01 can't take tasks.
type agent2 struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Operator     string     `json:"operator"`
	Allowed      bool       `json:"allowed"`
	Enabled      bool       `json:"enabled"`
	MayInterrupt bool       `json:"may_interrupt"`
	TaskTopics   []string   `json:"task_topics"`
	LastSeen     *time.Time `json:"last_seen"`
	Version      string     `json:"version,omitempty"`
}

func (s *Server) agents2(ctx context.Context, principal string) ([]agent2, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT g.agent, a.display_name, g.allowed, a.enabled, g.may_interrupt, a.last_seen, COALESCE(a.version,''),
		COALESCE((SELECT json_group_array(topic) FROM (SELECT topic FROM agent_topics WHERE agent = g.agent ORDER BY topic)), '[]')
		FROM grants g JOIN agents a ON a.id = g.agent WHERE g.principal = ? ORDER BY g.agent`, principal)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []agent2{}
	for rows.Next() {
		var g agent2
		var seen sql.NullString
		var topics string
		if err := rows.Scan(&g.ID, &g.Name, &g.Allowed, &g.Enabled, &g.MayInterrupt, &seen, &g.Version, &topics); err != nil {
			return nil, err
		}
		g.Operator, g.LastSeen = model.Operator(g.ID), optTS(seen)
		json.Unmarshal([]byte(topics), &g.TaskTopics)
		out = append(out, g)
	}
	return out, rows.Err()
}

// ---- Receipts ----

// handleReceipt is a device saying that it showed a notification. The address
// is the secret, and works once.
func (s *Server) handleReceipt(w http.ResponseWriter, r *http.Request) {
	err := s.withTx(r.Context(), func(t *txn) error {
		var device, ask string
		var marks bool
		hash := ids.Hash(r.PathValue("token"))
		if err := t.QueryRowContext(t.ctx, `SELECT device, ask, marks_ask FROM receipts WHERE hash = ?`, hash).Scan(&device, &ask, &marks); err != nil {
			return refuse(404, "not_found", "no such receipt")
		}
		if _, err := t.ExecContext(t.ctx, `DELETE FROM receipts WHERE hash = ?`, hash); err != nil {
			return err
		}
		if marks {
			if _, err := t.ExecContext(t.ctx, `UPDATE asks SET shown_at = ? WHERE id = ? AND shown_at IS NULL`, ts(t.now), ask); err != nil {
				return err
			}
		}
		_, err := t.ExecContext(t.ctx, `UPDATE devices SET last_shown = ? WHERE id = ?`, ts(t.now), device)
		return err
	})
	if s.txError(w, err) {
		w.WriteHeader(204)
	}
}
