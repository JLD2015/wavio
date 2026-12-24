package model

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jld2015/wavio/internal/ids"
	"github.com/jld2015/wavio/internal/jcs"
)

// HILP 2.0 (docs/spec/2.0).

// Version2 is the string 2.0 goes by until its final date is set.
const Version2 = "2.0-draft"

// Versions is what discovery lists.
var Versions = []string{Version, Version2}

// ApprovalFormat names what an approval's signature covers. It is separate
// from the protocol's version, so an old approval can still be checked.
const ApprovalFormat = "hilp-approval-1"

var (
	Kinds2       = []string{"question", "approval", "request", "notice", "alert"}
	AnswerTypes2 = []string{"choice", "text", "amount", "done", "none"}
	Outcomes2    = []string{"approved", "answered", "declined", "other", "question", "deferred"}
	actionTypeRe = regexp.MustCompile(`^[a-z0-9._-]{1,128}$`)
	currencyRe   = regexp.MustCompile(`^[A-Z]{3}$`)
)

// MaxApproval is the largest approval: all of it is signed.
const MaxApproval = 64 << 10

// Never is the stored expiry of what doesn't expire (a person's task).
var Never = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

// ValidTopic reports whether s is lower-case segments separated by "/".
func ValidTopic(s string) bool { return len(s) <= 128 && topicRe.MatchString(s) }

// UrgencyRank orders urgencies.
func UrgencyRank(u string) int {
	switch u {
	case "low":
		return 0
	case "critical":
		return 2
	}
	return 1
}

func oneLine(s string) bool { return !strings.ContainsAny(s, "\r\n\u2028\u2029") }

func validFacts(facts []Fact) *Problem {
	if len(facts) > 50 {
		return invalid("at most 50 facts")
	}
	for i, f := range facts {
		if strings.TrimSpace(f.Text) == "" && f.Quote == "" {
			return invalid("facts[%d] needs text or quote", i)
		}
		if f.Quote != "" && !f.Untrusted {
			return invalid("facts[%d]: a quote is another party's text and must be marked untrusted", i)
		}
	}
	return nil
}

// Validate2 checks an Ask made under 2.0 and fills its defaults.
func (a *Ask) Validate2(now time.Time) *Problem {
	if strings.TrimSpace(a.Key) == "" || utf8.RuneCountInString(a.Key) > 200 || !oneLine(a.Key) {
		return invalid("key is required: it names the matter, in one line of at most 200 characters")
	}
	if a.Kind == "" {
		a.Kind = "question"
	}
	if a.Kind == "task" {
		return invalid("only a person starts a task")
	}
	if len(a.Kind) > 64 {
		return invalid("kind is at most 64 characters")
	}
	approval := a.Kind == "approval"
	if a.Mode == "" {
		if approval {
			return invalid("an approval says its mode: live or test")
		}
		a.Mode = "live"
	}
	if a.Mode != "live" && a.Mode != "test" {
		return invalid("mode must be live or test")
	}
	if a.Topic != "" && !ValidTopic(a.Topic) {
		return invalid("topic must be lower-case segments separated by /")
	}
	if a.Urgency == "" {
		a.Urgency = "normal"
	}
	if a.Urgency != "normal" && a.Urgency != "critical" {
		return invalid("urgency must be normal or critical")
	}
	if a.Expires.IsZero() {
		if approval {
			return invalid("an approval says when it expires: how long the yes is good for, your own next run included")
		}
		a.Expires = now.Add(14 * 24 * time.Hour).Truncate(time.Second)
	}
	a.Expires = a.Expires.UTC()
	if !a.Expires.After(now) {
		return invalid("expires is in the past")
	}
	if a.Expires.After(now.Add(366 * 24 * time.Hour)) {
		return invalid("expires is more than a year away")
	}
	if a.NotBefore != nil && !a.NotBefore.Before(a.Expires) {
		return invalid("not_before must be before expires")
	}
	for k := range a.Ext {
		if !extRe.MatchString(k) {
			return invalid("extension names are reverse domain names, such as com.example.thing")
		}
	}
	for _, c := range a.Critical {
		return &Problem{Status: 422, Code: "unsupported_extension", Detail: "critical extension not supported: " + c}
	}
	if a.IfUnanswered != "" {
		if a.Kind != "question" && a.Kind != "request" {
			return invalid("if_unanswered is for questions and requests")
		}
		if utf8.RuneCountInString(a.IfUnanswered) > 200 {
			return invalid("if_unanswered is at most 200 characters")
		}
	}
	if approval {
		if a.Answer != nil {
			return invalid("an approval has no answer: the app draws the approve button itself")
		}
		if a.Action == nil || !actionTypeRe.MatchString(a.Action.Type) {
			return invalid("an approval needs an action, with a type of a-z 0-9 . _ -")
		}
		a.Action.Digest = ""
		if p := validParams(a.Action.Params); p != nil {
			return p
		}
	} else if a.Action != nil {
		return invalid("only approvals carry an action")
	}
	return validPrompt(a.Kind, a.Title, a.Detail, a.Facts, a.Recommendation, &a.Answer)
}

// ValidateFollowUp2 checks a further question on an Ask of the given kind.
func ValidateFollowUp2(title, detail string, facts []Fact, rec *Recommendation, answer **AnswerSpec) *Problem {
	return validPrompt("question", title, detail, facts, rec, answer)
}

// ValidateMore2 checks the detail and facts a follow-up on an approval brings.
func ValidateMore2(detail string, facts []Fact) *Problem {
	if strings.TrimSpace(detail) == "" && len(facts) == 0 {
		return invalid("a follow-up on an approval brings detail, facts or both")
	}
	if utf8.RuneCountInString(detail) > 20000 {
		return invalid("detail is at most 20000 characters")
	}
	return validFacts(facts)
}

func validPrompt(kind, title, detail string, facts []Fact, rec *Recommendation, answer **AnswerSpec) *Problem {
	if strings.TrimSpace(title) == "" || utf8.RuneCountInString(title) > 200 || !oneLine(title) {
		return invalid("title is required, one line of at most 200 characters")
	}
	if utf8.RuneCountInString(detail) > 20000 {
		return invalid("detail is at most 20000 characters")
	}
	if p := validFacts(facts); p != nil {
		return p
	}
	if rec != nil && strings.TrimSpace(rec.Reason) == "" {
		return invalid("a recommendation has a reason")
	}
	if kind == "approval" {
		if rec == nil || (rec.Outcome != "approved" && rec.Outcome != "declined") {
			return invalid("an approval needs a recommendation: outcome approved or declined, and a reason")
		}
		if rec.Option != "" || len(rec.Value) > 0 {
			return invalid("an approval recommends an outcome, not an option or a value")
		}
		return nil
	}
	if *answer == nil {
		switch kind {
		case "request":
			*answer = &AnswerSpec{Type: "done"}
		case "notice", "alert":
			*answer = &AnswerSpec{Type: "none"}
		default:
			*answer = &AnswerSpec{Type: "text"}
		}
	}
	s := *answer
	if !In(s.Type, AnswerTypes2) {
		return invalid("answer.type must be choice, text, amount, done or none")
	}
	if s.Type == "amount" && !currencyRe.MatchString(s.Currency) {
		return invalid("an amount needs an ISO 4217 currency")
	}
	if p := s.validate(); p != nil {
		return p
	}
	if s.Type == "choice" {
		for _, o := range s.Options {
			if o.Text != "" {
				return invalid("options have no text of their own: every answer takes the person's words")
			}
		}
		if (rec == nil && kind == "question") || (rec != nil && s.option(rec.Option) == nil) {
			return invalid("a choice needs a recommendation: one of the options, and a reason")
		}
	} else if rec != nil && rec.Option != "" {
		return invalid("only a choice recommends an option")
	}
	if rec != nil && rec.Outcome != "" {
		return invalid("only an approval recommends an outcome")
	}
	return nil
}

// validParams refuses what two readers could understand differently: a member
// that appears twice, or an integer beyond 2^53.
func validParams(raw json.RawMessage) *Problem {
	if len(raw) == 0 || bytes.TrimSpace(raw)[0] != '{' {
		return invalid("action.params must be an object")
	}
	v, err := jcs.ParseStrict(raw)
	if err != nil {
		return invalid("action.params: %v", err)
	}
	if err := exactNumbers(v); err != nil {
		return invalid("action.params: %v", err)
	}
	if _, err := jcs.Canonicalize(raw); err != nil {
		return invalid("action.params: %v", err)
	}
	return nil
}

func exactNumbers(v any) error {
	switch t := v.(type) {
	case json.Number:
		f, err := t.Float64()
		if err != nil {
			return err
		}
		// Compared as written: as a float, 2^53+1 already reads as 2^53.
		x, _, err := big.ParseFloat(t.String(), 10, 256, big.ToNearestEven)
		if err != nil {
			return err
		}
		if f == math.Trunc(f) && x.Abs(x).Cmp(big.NewFloat(1<<53)) > 0 {
			return fmt.Errorf("%s is beyond 2^53: send it as a string", t)
		}
	case []any:
		for _, e := range t {
			if err := exactNumbers(e); err != nil {
				return err
			}
		}
	case map[string]any:
		for _, e := range t {
			if err := exactNumbers(e); err != nil {
				return err
			}
		}
	}
	return nil
}

// SameAction reports whether two actions are the same: type, and params in
// their RFC 8785 canonical form.
func SameAction(a, b *Action) bool {
	if a == nil || b == nil || a.Type != b.Type {
		return false
	}
	if validParams(a.Params) != nil || validParams(b.Params) != nil {
		return false
	}
	x, err1 := jcs.Canonicalize(a.Params)
	y, err2 := jcs.Canonicalize(b.Params)
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}

// SameAnswer reports whether two Asks want the same kind of answer: the type,
// its currency and the same option ids.
func SameAnswer(a, b *AnswerSpec) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Type != b.Type || a.Currency != b.Currency || len(a.Options) != len(b.Options) {
		return false
	}
	for _, o := range a.Options {
		if b.option(o.ID) == nil {
			return false
		}
	}
	return true
}

// ValidateResponse2 checks the parts of a 2.0 response that don't depend on
// the state of its Ask.
func ValidateResponse2(r *Response, kind, mode string, spec *AnswerSpec, now, expires time.Time) *Problem {
	if !ids.ValidULID(r.ID) {
		return invalid("response id must be a ULID")
	}
	if !In(r.Outcome, Outcomes2) {
		return invalid("outcome must be approved, answered, declined, other, question or deferred")
	}
	if r.Outcome == "approved" && kind != "approval" {
		return invalid("only an approval is approved")
	}
	if r.Outcome == "answered" && kind == "approval" {
		return invalid("an approval is approved or declined, not answered")
	}
	if r.Revision < 1 {
		return invalid("revision is required: the one that was on the screen")
	}
	if r.At.IsZero() || r.At.Nanosecond() != 0 {
		return invalid("at is required, in whole seconds")
	}
	if r.At.After(now.Add(5 * time.Minute)) {
		return invalid("at is in the future")
	}
	if utf8.RuneCountInString(r.Note) > 4000 {
		return invalid("note is at most 4000 characters")
	}
	words := strings.TrimSpace(r.Note) != ""
	switch {
	case r.Outcome == "approved" && r.Note != "":
		return invalid("a yes with words is not a yes: send the words as other")
	case (r.Outcome == "other" || r.Outcome == "question") && !words:
		return invalid("%s needs a note", r.Outcome)
	}
	if r.Outcome == "deferred" {
		if r.Until == nil || !r.Until.After(now) {
			return invalid("deferred needs until, in the future")
		}
		if !r.Until.Before(expires) {
			return invalid("until must be before the Ask expires")
		}
	} else if r.Until != nil {
		return invalid("until goes with deferred only")
	}
	if r.Always != "" {
		if strings.TrimSpace(r.Always) == "" || utf8.RuneCountInString(r.Always) > 1000 {
			return invalid("always is 1 to 1000 characters")
		}
		if mode == "test" {
			return invalid("a test Ask takes nothing that lasts")
		}
		if !In(r.Outcome, []string{"answered", "other", "declined"}) {
			return invalid("always goes with answered, other or declined")
		}
		if kind == "approval" && r.Outcome != "declined" {
			return invalid("a lasting yes can't replace an approval")
		}
	}
	if r.Outcome != "approved" && (r.Signed != "" || r.Proof != nil) {
		return invalid("only approved is signed")
	}
	if r.Outcome != "answered" {
		if !null(r.Value) {
			return invalid("value goes with answered only")
		}
		r.Value = nil
		return nil
	}
	return validValue2(r, spec)
}

func null(raw json.RawMessage) bool {
	return len(raw) == 0 || string(bytes.TrimSpace(raw)) == "null"
}

func validValue2(r *Response, spec *AnswerSpec) *Problem {
	if spec.Type == "none" {
		if !null(r.Value) {
			return invalid("this Ask takes no value")
		}
		r.Value = nil
		return nil
	}
	// The value has exactly the members of its type: words go in note.
	var m map[string]json.RawMessage
	if json.Unmarshal(r.Value, &m) != nil {
		return invalid("value must have the form the Ask's answer type says")
	}
	if _, ok := m["text"]; ok && spec.Type != "text" {
		return invalid("words go in note, not in value")
	}
	return validateValue(r.Value, spec)
}

// ToLegacy turns a 2.0 response into the form a 2027-01 agent reads: a note is
// value.text, and other is an answer of {"text"} alone.
func ToLegacy(r *Response) *Problem {
	if r.Always != "" {
		return invalid("an Ask made under 2027-01 takes no lasting answer")
	}
	text := func() json.RawMessage {
		if r.Note == "" {
			return nil
		}
		b, _ := json.Marshal(map[string]string{"text": r.Note})
		return b
	}
	switch r.Outcome {
	case "other":
		r.Outcome, r.Value = "answered", text()
	case "question", "declined":
		r.Value = text()
	case "deferred":
		if r.Until == nil {
			return invalid("deferred needs until")
		}
		v := map[string]any{"until": r.Until}
		if r.Note != "" {
			v["text"] = r.Note
		}
		r.Value, _ = json.Marshal(v)
	case "answered":
		if r.Note != "" {
			v := map[string]any{}
			if !null(r.Value) {
				if err := json.Unmarshal(r.Value, &v); err != nil {
					return invalid("value: %v", err)
				}
			}
			v["text"] = r.Note
			r.Value, _ = json.Marshal(v)
		}
	default:
		return invalid("outcome %s is not for this Ask", r.Outcome)
	}
	r.Note, r.Until, r.Revision, r.Replaces = "", nil, 0, ""
	return nil
}

// FromLegacy is how a 2027-01 response reads in 2.0. spec is the answer it
// replies to. The signature stays with the original (value and proof).
func FromLegacy(r Response, spec *AnswerSpec) Response {
	var v map[string]json.RawMessage
	json.Unmarshal(r.Value, &v)
	var text string
	json.Unmarshal(v["text"], &text)
	switch r.Outcome {
	case "deferred":
		var u time.Time
		if json.Unmarshal(v["until"], &u) == nil {
			r.Until = &u
		}
		r.Note, r.Value = text, nil
	case "question", "declined":
		r.Note, r.Value = text, nil
	case "answered":
		textType := spec != nil && (spec.Type == "text" || !In(spec.Type, AnswerTypes))
		if text == "" || textType {
			break
		}
		if len(v) == 1 {
			if spec == nil || spec.Type != "none" {
				r.Outcome = "other"
			}
			r.Note, r.Value = text, nil
			break
		}
		delete(v, "text")
		r.Note = text
		r.Value, _ = json.Marshal(v)
	}
	if r.StandingRule != nil {
		r.Always = r.StandingRule.Text
	}
	return r
}

// ---- What an approval signs (docs/spec/2.0/client-api.md, section 7) ----

// Shown is the text the person read.
type Shown struct {
	Title          string          `json:"title"`
	Detail         *string         `json:"detail"`
	Facts          []Fact          `json:"facts"`
	Recommendation *Recommendation `json:"recommendation"`
	FollowUp       *ShownFollowUp  `json:"follow_up"`
}

// ShownFollowUp is what the latest follow-up added.
type ShownFollowUp struct {
	Detail *string `json:"detail"`
	Facts  []Fact  `json:"facts"`
}

// Approval is the object whose bytes are signed.
type Approval struct {
	Format    string    `json:"format"`
	Ask       string    `json:"ask"`
	Revision  int       `json:"revision"`
	Agent     string    `json:"agent"`
	Principal string    `json:"principal"`
	Mode      string    `json:"mode"`
	Expires   time.Time `json:"expires"`
	Shown     Shown     `json:"shown"`
	Action    *Action   `json:"action"`
	Response  string    `json:"response"`
	Outcome   string    `json:"outcome"`
	At        string    `json:"at"`
}

// OrNull makes an absent text null, as the signed object needs.
func OrNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// ParseApproval reads signed bytes strictly: no member twice, none missing,
// none unknown, and only the format above. Check the signature first.
func ParseApproval(b []byte) (*Approval, error) {
	v, err := jcs.ParseStrict(b)
	if err != nil {
		return nil, err
	}
	top, err := members(v, "the approval", "format", "ask", "revision", "agent", "principal", "mode", "expires", "shown", "action", "response", "outcome", "at")
	if err != nil {
		return nil, err
	}
	if top["format"] != ApprovalFormat {
		return nil, fmt.Errorf("format is not %s", ApprovalFormat)
	}
	shown, err := members(top["shown"], "shown", "title", "detail", "facts", "recommendation", "follow_up")
	if err != nil {
		return nil, err
	}
	if shown["follow_up"] != nil {
		if _, err := members(shown["follow_up"], "shown.follow_up", "detail", "facts"); err != nil {
			return nil, err
		}
	}
	if err := exactNumbers(top["action"]); err != nil {
		return nil, err
	}
	var a Approval
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, err
	}
	if a.Action == nil {
		return nil, fmt.Errorf("action is missing")
	}
	return &a, nil
}

func members(v any, what string, want ...string) (map[string]any, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s is not an object", what)
	}
	for _, k := range want {
		if _, ok := m[k]; !ok {
			return nil, fmt.Errorf("%s has no %q", what, k)
		}
	}
	if len(m) != len(want) {
		return nil, fmt.Errorf("%s has an unknown member", what)
	}
	return m, nil
}

// CheckApproval compares signed bytes with what the server has on record.
// Every value must be the same, by RFC 8785 canonical form.
func CheckApproval(signed string, want *Approval) *Problem {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(signed, "="))
	bad := func(d string) *Problem { return &Problem{Status: 422, Code: "bad_signature", Detail: d} }
	if err != nil {
		return bad("signed is the signed bytes in base64url")
	}
	if _, err := ParseApproval(b); err != nil {
		return bad("signed: " + err.Error())
	}
	got, err := jcs.Canonicalize(b)
	if err != nil {
		return bad("signed: " + err.Error())
	}
	exp, err := jcs.Marshal(want)
	if err != nil {
		return bad(err.Error())
	}
	if !bytes.Equal(got, exp) {
		return bad("what was signed is not what this Ask says")
	}
	return nil
}
