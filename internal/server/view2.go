package server

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jld2015/wavio/internal/model"
)

// How HILP 2.0 shows an Ask, whichever version it was made under.

// View2 is an Ask as it stands now, for a 2.0 agent or app.
type View2 struct {
	ID             string                     `json:"id"`
	Key            *string                    `json:"key"`
	Agent          string                     `json:"agent"`
	AgentInfo      AgentInfo                  `json:"agent_info"`
	Principal      string                     `json:"principal"`
	Topic          string                     `json:"topic,omitempty"`
	Kind           string                     `json:"kind"`
	Mode           string                     `json:"mode"`
	Title          string                     `json:"title"`
	Detail         string                     `json:"detail,omitempty"`
	Facts          []model.Fact               `json:"facts,omitempty"`
	Recommendation *model.Recommendation      `json:"recommendation,omitempty"`
	Answer         *model.AnswerSpec          `json:"answer,omitempty"`
	Action         *model.Action              `json:"action,omitempty"`
	Urgency        string                     `json:"urgency"`
	NotBefore      *time.Time                 `json:"not_before,omitempty"`
	Expires        *time.Time                 `json:"expires"`
	IfUnanswered   string                     `json:"if_unanswered,omitempty"`
	Ext            map[string]json.RawMessage `json:"ext,omitempty"`
	MadeUnder      string                     `json:"made_under"`
	Revision       int                        `json:"revision"`
	State          string                     `json:"state"`
	ReleasedAt     *time.Time                 `json:"released_at"`
	ShownAt        *time.Time                 `json:"shown_at"`
	DeferredUntil  *time.Time                 `json:"deferred_until"`
	Always         *string                    `json:"always"`
	Used           *Used                      `json:"used"`
	FollowUp       *FollowUp                  `json:"follow_up,omitempty"`
	Response       *Response2                 `json:"response"`
	Responses      []Response2                `json:"responses"`
	Resolution     *Resolution                `json:"resolution,omitempty"`
	Withdrawal     *Withdrawal                `json:"withdrawal,omitempty"`
	Previous       json.RawMessage            `json:"previous,omitempty"`
	Reminders      int                        `json:"reminders"`
	Created        time.Time                  `json:"created"`
	Updated        time.Time                  `json:"updated"`
	Version        string                     `json:"version"`
	Log            []event2Row                `json:"log,omitempty"`

	// Only on an Ask made under 2027-01.
	Assurance string      `json:"assurance,omitempty"`
	AlsoFor   []AgentInfo `json:"also_for,omitempty"`
}

// Used says when an answer was spent, and by which event.
type Used struct {
	At    time.Time `json:"at"`
	Event string    `json:"event"`
}

// Response2 is one answer.
type Response2 struct {
	ID       string          `json:"id"`
	Outcome  string          `json:"outcome"`
	Value    json.RawMessage `json:"value"`
	Note     *string         `json:"note"`
	Always   string          `json:"always,omitempty"`
	Until    *time.Time      `json:"until,omitempty"`
	FollowUp string          `json:"follow_up,omitempty"`
	Replaces string          `json:"replaces,omitempty"`
	Revision int             `json:"revision,omitempty"`
	At       time.Time       `json:"at"`
	Received time.Time       `json:"received"`
	By       string          `json:"by,omitempty"`
	Device   string          `json:"device,omitempty"`
	Signed   string          `json:"signed,omitempty"`
	Proof    *model.Proof    `json:"proof,omitempty"`
}

func response2(r model.Response, legacy *model.AnswerSpec, isLegacy bool) Response2 {
	if isLegacy {
		r = model.FromLegacy(r, legacy)
	}
	out := Response2{ID: r.ID, Outcome: r.Outcome, Value: r.Value, Note: model.OrNull(r.Note), Always: r.Always, Until: r.Until, FollowUp: r.FollowUp,
		Replaces: r.Replaces, Revision: r.Revision, At: r.At, Received: r.Received, By: r.By, Device: r.Device, Signed: r.Signed, Proof: r.Proof}
	if len(out.Value) == 0 {
		out.Value = json.RawMessage("null")
	}
	return out
}

func (s *Server) view2(ctx context.Context, q queryer, a *askRow, withLog bool) (*View2, error) {
	v, err := s.view(ctx, q, a, false, true)
	if err != nil {
		return nil, err
	}
	o := &View2{ID: a.ID, Agent: a.Agent, AgentInfo: v.AgentInfo, Principal: a.Principal, Topic: a.Topic, Kind: a.Kind, Mode: a.Mode,
		Title: v.Title, Detail: v.Detail, Facts: v.Facts, Recommendation: v.Recommendation, Answer: v.Answer, Action: v.Action, Urgency: a.Urgency,
		NotBefore: a.NotBefore, IfUnanswered: v.IfUnanswered, Ext: v.Ext, MadeUnder: a.Proto, Revision: a.Revision, State: a.State,
		ReleasedAt: a.ReleasedAt, ShownAt: a.ShownAt, DeferredUntil: a.DeferredUntil, Always: model.OrNull(a.Always), FollowUp: v.FollowUp,
		Responses: []Response2{}, Resolution: v.Resolution, Withdrawal: v.Withdrawal, Reminders: a.Reminders,
		Created: a.CreatedAt, Updated: a.UpdatedAt, Version: v.Version, AlsoFor: v.AlsoFor}
	if a.Expires.Before(model.Never) {
		o.Expires = &v.Expires
	}
	o.Key = model.OrNull(a.Key)
	if !a.v2() {
		o.Key = model.OrNull(a.Dedupe)
		o.Assurance = a.Assurance
	}
	if a.UsedAt != nil {
		o.Used = &Used{At: *a.UsedAt, Event: a.UsedEvent}
	}
	if a.Previous != "" {
		o.Previous = json.RawMessage(a.Previous)
	}
	for i := range v.Responses {
		o.Responses = append(o.Responses, response2(v.Responses[i], v.specOf(&v.Responses[i]), !a.v2()))
	}
	if n := len(o.Responses); n > 0 {
		o.Response = &o.Responses[n-1]
	}
	if withLog {
		o.Log = []event2Row{}
		for _, e := range v.events {
			o.Log = append(o.Log, event2(e, v, a.v2()))
		}
	}
	return o, nil
}

// event2Row is one entry of the log and of the change feed.
type event2Row struct {
	ID    string    `json:"id"`
	Ask   string    `json:"ask"`
	Type  string    `json:"type"`
	Actor string    `json:"actor"`
	State string    `json:"state"`
	At    time.Time `json:"at"`
	Body  any       `json:"body"`
}

// 2.0's names for what 2027-01 calls otherwise.
var eventNames = map[string]string{"updated": "update", "withdrawn": "withdraw", "resolved": "resolve"}

func event2(e *eventRow, v *AskView, made2 bool) event2Row {
	o := event2Row{ID: e.ID, Ask: e.Ask, Type: e.Type, Actor: e.Actor, State: e.State, At: e.At, Body: e.Body}
	if n, ok := eventNames[e.Type]; ok {
		o.Type = n
	}
	if e.Type == "response" {
		var r model.Response
		json.Unmarshal(e.Body, &r)
		o.Body = response2(r, v.specOf(&r), !made2)
	}
	return o
}

func (s *Server) events2(ctx context.Context, q queryer, evs []*eventRow) ([]event2Row, error) {
	out := []event2Row{}
	type seen struct {
		v    *AskView
		row2 bool
	}
	views := map[string]seen{}
	for _, e := range evs {
		x, ok := views[e.Ask]
		if !ok && e.Type == "response" {
			a, err := loadAsk(ctx, q, e.Ask)
			if err != nil {
				return nil, err
			}
			v, err := s.view(ctx, q, a, false, true)
			if err != nil {
				return nil, err
			}
			x = seen{v, a.v2()}
			views[e.Ask] = x
		}
		out = append(out, event2(e, x.v, x.row2))
	}
	return out, nil
}

// approvalOnRecord is what the signature on an approval of this Ask covers,
// from the server's own record.
func (s *Server) approvalOnRecord(ctx context.Context, q queryer, a *askRow, response, at string) (*model.Approval, error) {
	v, err := s.view(ctx, q, a, false, true)
	if err != nil {
		return nil, err
	}
	w := &model.Approval{Format: model.ApprovalFormat, Ask: a.ID, Revision: a.Revision, Agent: a.Agent, Principal: a.Principal, Mode: a.Mode,
		Expires: v.Expires, Action: v.Action, Response: response, Outcome: "approved", At: at,
		Shown: model.Shown{Title: v.Title, Detail: model.OrNull(v.Detail), Facts: someFacts(v.Facts), Recommendation: v.Recommendation}}
	if f := v.FollowUp; f != nil {
		w.Shown.FollowUp = &model.ShownFollowUp{Detail: model.OrNull(f.Detail), Facts: someFacts(f.Facts)}
	}
	return w, nil
}

func someFacts(f []model.Fact) []model.Fact {
	if len(f) == 0 {
		return nil // null, as the Ask view leaves it out
	}
	return f
}
