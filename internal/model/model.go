// Package model defines HILP's messages (Ask, Response, agent events) and
// the rules that make them valid, independent of storage and HTTP.
package model

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jld2015/wavio/internal/ids"
	"github.com/jld2015/wavio/internal/jcs"
)

// Version is the older of the two protocol versions this server speaks.
// Asks made under it are finished under it (docs/spec/2.0/changes.md, Moving
// over); Version2 is in v2.go.
const Version = "2027-01"

// Kinds, answer types, states, outcomes and urgencies of version 2027-01.
var (
	Kinds       = []string{"question", "approval", "request", "notice", "alert"}
	AnswerTypes = []string{"confirm", "choice", "multi", "text", "number", "amount", "date", "form", "none", "done"}
	Urgencies   = []string{"low", "normal", "critical"}
	Outcomes    = []string{"answered", "declined", "deferred", "question"}
	OpenStates  = []string{"submitted", "held", "delivered", "seen", "answered", "input_required"}
)

// States.
const (
	Submitted     = "submitted"
	Held          = "held"
	Delivered     = "delivered"
	Seen          = "seen"
	Answered      = "answered"
	InputRequired = "input_required"
	Resolved      = "resolved"
	Expired       = "expired"
	Withdrawn     = "withdrawn"
)

func In(s string, set []string) bool {
	for _, v := range set {
		if v == s {
			return true
		}
	}
	return false
}

// Terminal reports whether no further event may change the Ask.
func Terminal(state string) bool { return state == Resolved || state == Expired || state == Withdrawn }

// Answerable reports whether the principal may respond in this state.
func Answerable(state string) bool {
	return state == Delivered || state == Seen || state == InputRequired
}

type Fact struct {
	Text      string     `json:"text"`
	Source    string     `json:"source,omitempty"`
	At        *time.Time `json:"at,omitempty"`
	Quote     string     `json:"quote,omitempty"`
	Untrusted bool       `json:"untrusted,omitempty"`
	Sensitive bool       `json:"sensitive,omitempty"`
}

type Recommendation struct {
	// Outcome is what a 2.0 approval recommends: approved or declined.
	Outcome string          `json:"outcome,omitempty"`
	Option  string          `json:"option,omitempty"`
	Value   json.RawMessage `json:"value,omitempty"`
	Reason  string          `json:"reason"`
}

type Option struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	// Text is "required" or "optional" when the option carries free text,
	// such as "Otto may say: <text>".
	Text string `json:"text,omitempty"`
}

type AnswerSpec struct {
	Type     string          `json:"type"`
	Options  []Option        `json:"options,omitempty"`
	Min      *float64        `json:"min,omitempty"`
	Max      *float64        `json:"max,omitempty"`
	Currency string          `json:"currency,omitempty"`
	Schema   json.RawMessage `json:"schema,omitempty"`
	// Placeholder is a hint for text answers.
	Placeholder string `json:"placeholder,omitempty"`
}

type Action struct {
	Type   string          `json:"type"`
	Params json.RawMessage `json:"params"`
	Digest string          `json:"digest,omitempty"`
}

// Ask is what an agent submits.
type Ask struct {
	HILP           string          `json:"hilp"`
	ID             string          `json:"id"`
	Agent          string          `json:"agent"`
	Principal      string          `json:"principal"`
	Topic          string          `json:"topic,omitempty"`
	Kind           string          `json:"kind"`
	Mode           string          `json:"mode"`
	Title          string          `json:"title"`
	Detail         string          `json:"detail,omitempty"`
	Facts          []Fact          `json:"facts,omitempty"`
	Recommendation *Recommendation `json:"recommendation,omitempty"`
	Answer         *AnswerSpec     `json:"answer,omitempty"`
	Action         *Action         `json:"action,omitempty"`
	Assurance      string          `json:"assurance,omitempty"`
	Urgency        string          `json:"urgency,omitempty"`
	NotBefore      *time.Time      `json:"not_before,omitempty"`
	Expires        time.Time       `json:"expires"`
	Dedupe         string          `json:"dedupe,omitempty"`
	// Key and IfUnanswered are 2.0's.
	Key          string                     `json:"key,omitempty"`
	IfUnanswered string                     `json:"if_unanswered,omitempty"`
	Ext          map[string]json.RawMessage `json:"ext,omitempty"`
	Critical     []string                   `json:"critical,omitempty"`
}

// Problem is a validation failure, reported as RFC 9457 problem details.
type Problem struct {
	Status int
	Code   string
	Detail string
	// Extra members of the reply, such as the Ask that is in the way.
	Extra map[string]any
}

func (p *Problem) Error() string { return p.Code + ": " + p.Detail }

func invalid(format string, a ...any) *Problem {
	return &Problem{Status: 422, Code: "invalid", Detail: fmt.Sprintf(format, a...)}
}

var (
	topicRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*(/[a-z0-9][a-z0-9._-]*)*$`)
	optionRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	addressRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._+-]*@[a-z0-9-]+(\.[a-z0-9-]+)+$`)
	extRe     = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+$`)
	dateRe    = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	amountRe  = regexp.MustCompile(`^-?\d{1,15}(\.\d{1,4})?$`)
)

// ValidAddress reports whether s looks like a principal or agent address.
func ValidAddress(s string) bool { return len(s) <= 254 && addressRe.MatchString(s) }

// Operator returns the domain part of an agent address.
func Operator(addr string) string {
	if i := strings.LastIndexByte(addr, '@'); i >= 0 {
		return addr[i+1:]
	}
	return ""
}

// ActionDigest computes the digest an approval is bound to: SHA-256 over the
// RFC 8785 canonical JSON of {"mode", "params", "type"}.
func ActionDigest(mode string, a *Action) (string, error) {
	return jcs.Digest(map[string]any{"mode": mode, "type": a.Type, "params": a.Params})
}

// Validate checks a submitted Ask and fills defaults. now is the server time.
func (a *Ask) Validate(now time.Time) *Problem {
	if a.HILP != Version {
		return &Problem{Status: 400, Code: "unsupported_version", Detail: "hilp must be " + Version}
	}
	if !ids.ValidULID(a.ID) {
		return invalid("id must be a ULID")
	}
	if !ValidAddress(a.Principal) {
		return invalid("principal must be an address")
	}
	if a.Topic != "" && (len(a.Topic) > 128 || !topicRe.MatchString(a.Topic)) {
		return invalid("topic must be lower-case segments separated by /")
	}
	if !In(a.Kind, Kinds) {
		// Unknown kinds are accepted and rendered as title, facts and free text.
		if a.Kind == "" || len(a.Kind) > 64 {
			return invalid("kind is required")
		}
	}
	if a.Mode == "" {
		return invalid("mode is required: live or test")
	}
	if a.Mode != "live" && a.Mode != "test" {
		return invalid("mode must be live or test")
	}
	if strings.TrimSpace(a.Title) == "" || utf8.RuneCountInString(a.Title) > 200 {
		return invalid("title is required, at most 200 characters")
	}
	if utf8.RuneCountInString(a.Detail) > 20000 {
		return invalid("detail is at most 20000 characters")
	}
	if len(a.Facts) > 50 {
		return invalid("at most 50 facts")
	}
	for i, f := range a.Facts {
		if strings.TrimSpace(f.Text) == "" && f.Quote == "" {
			return invalid("facts[%d] needs text or quote", i)
		}
		if f.Quote != "" && !f.Untrusted {
			return invalid("facts[%d]: a quote is third-party text and must be marked untrusted", i)
		}
	}
	if a.Urgency == "" {
		a.Urgency = "normal"
	}
	if !In(a.Urgency, Urgencies) {
		return invalid("urgency must be low, normal or critical")
	}
	if a.Expires.IsZero() {
		return invalid("expires is required")
	}
	if !a.Expires.After(now) {
		return invalid("expires is in the past")
	}
	if a.Expires.After(now.Add(366 * 24 * time.Hour)) {
		return invalid("expires is more than a year away")
	}
	if a.NotBefore != nil && !a.NotBefore.Before(a.Expires) {
		return invalid("not_before must be before expires")
	}
	if len(a.Dedupe) > 200 {
		return invalid("dedupe is at most 200 characters")
	}
	for k := range a.Ext {
		if !extRe.MatchString(k) {
			return invalid("extension names are reverse domain names, such as com.example.thing")
		}
	}
	for _, c := range a.Critical {
		// This server implements no extensions, so any critical one is unsupported.
		return &Problem{Status: 422, Code: "unsupported_extension", Detail: "critical extension not supported: " + c}
	}

	// Answer.
	if a.Answer == nil {
		switch a.Kind {
		case "notice", "alert":
			a.Answer = &AnswerSpec{Type: "none"}
		case "request":
			a.Answer = &AnswerSpec{Type: "done"}
		default:
			return invalid("answer is required")
		}
	}
	if p := a.Answer.validate(); p != nil {
		return p
	}

	// Recommendation.
	if a.Kind == "question" || a.Kind == "approval" {
		if a.Recommendation == nil || strings.TrimSpace(a.Recommendation.Reason) == "" {
			return invalid("a %s needs a recommendation with a reason", a.Kind)
		}
	}
	if r := a.Recommendation; r != nil {
		if r.Option != "" && a.Answer.option(r.Option) == nil {
			return invalid("recommendation.option is not one of the options")
		}
	}

	// Approval.
	switch {
	case a.Kind == "approval":
		if a.Action == nil {
			return invalid("an approval needs an action")
		}
		if a.Answer.Type != "choice" && a.Answer.Type != "confirm" {
			return invalid("an approval's answer is a choice or a confirm")
		}
		if a.Assurance == "" {
			a.Assurance = "A2"
		}
	case a.Action != nil:
		return invalid("only approvals carry an action")
	}
	if a.Assurance == "" {
		a.Assurance = "A1"
	}
	if a.Assurance != "A1" && a.Assurance != "A2" {
		return invalid("assurance must be A1 or A2")
	}
	if a.Assurance == "A2" && a.Kind != "approval" {
		return invalid("A2 is for approvals, which are bound to an action")
	}
	if a.Action != nil {
		if a.Action.Type == "" || len(a.Action.Type) > 128 || len(a.Action.Params) == 0 || a.Action.Params[0] != '{' {
			return invalid("action needs a type and an object of params")
		}
		want, err := ActionDigest(a.Mode, a.Action)
		if err != nil {
			return invalid("action.params: %v", err)
		}
		if a.Action.Digest != want {
			return &Problem{Status: 422, Code: "digest_mismatch", Detail: "action.digest must be " + want}
		}
	}
	return nil
}

func (s *AnswerSpec) option(id string) *Option {
	for i := range s.Options {
		if s.Options[i].ID == id {
			return &s.Options[i]
		}
	}
	return nil
}

func (s *AnswerSpec) validate() *Problem {
	if !In(s.Type, AnswerTypes) {
		if s.Type == "" || len(s.Type) > 64 {
			return invalid("answer.type is required")
		}
		return nil // unknown: clients fall back to free text
	}
	switch s.Type {
	case "choice", "multi":
		if len(s.Options) < 1 || len(s.Options) > 20 {
			return invalid("a %s has 1 to 20 options", s.Type)
		}
		seen := map[string]bool{}
		for _, o := range s.Options {
			if !optionRe.MatchString(o.ID) || seen[o.ID] {
				return invalid("option ids must be unique, letters, digits, . _ -")
			}
			seen[o.ID] = true
			if strings.TrimSpace(o.Label) == "" || utf8.RuneCountInString(o.Label) > 80 {
				return invalid("option %q needs a label of at most 80 characters", o.ID)
			}
			if o.Text != "" && o.Text != "required" && o.Text != "optional" {
				return invalid("option text must be required or optional")
			}
		}
	case "amount":
		if len(s.Currency) != 3 || strings.ToUpper(s.Currency) != s.Currency {
			return invalid("an amount needs an ISO 4217 currency")
		}
	case "form":
		if _, err := parseFormSchema(s.Schema); err != nil {
			return invalid("answer.schema: %v", err)
		}
	}
	return nil
}

// FormSchema is MCP's flat elicitation schema.
type FormSchema struct {
	Type       string               `json:"type"`
	Properties map[string]FormField `json:"properties"`
	Required   []string             `json:"required,omitempty"`
}

type FormField struct {
	Type        string   `json:"type"`
	Title       string   `json:"title,omitempty"`
	Description string   `json:"description,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	EnumNames   []string `json:"enumNames,omitempty"`
	MinLength   *int     `json:"minLength,omitempty"`
	MaxLength   *int     `json:"maxLength,omitempty"`
	Minimum     *float64 `json:"minimum,omitempty"`
	Maximum     *float64 `json:"maximum,omitempty"`
	Format      string   `json:"format,omitempty"`
	Default     any      `json:"default,omitempty"`
}

func parseFormSchema(raw json.RawMessage) (*FormSchema, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("a form needs a schema")
	}
	var fs FormSchema
	if err := json.Unmarshal(raw, &fs); err != nil {
		return nil, err
	}
	if fs.Type != "object" || len(fs.Properties) == 0 || len(fs.Properties) > 30 {
		return nil, fmt.Errorf("an object with 1 to 30 properties")
	}
	for name, f := range fs.Properties {
		if !In(f.Type, []string{"string", "number", "integer", "boolean"}) {
			return nil, fmt.Errorf("property %q: type must be string, number, integer or boolean", name)
		}
	}
	for _, r := range fs.Required {
		if _, ok := fs.Properties[r]; !ok {
			return nil, fmt.Errorf("required property %q is not defined", r)
		}
	}
	return &fs, nil
}
