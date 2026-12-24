package model

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jld2015/wavio/internal/ids"
	"github.com/jld2015/wavio/internal/jcs"
)

// Response is what a client submits on behalf of the principal. The server
// fills By, Via, Device, Assurance and Received.
type Response struct {
	ID           string          `json:"id"`
	Ask          string          `json:"ask"`
	FollowUp     string          `json:"follow_up,omitempty"`
	Outcome      string          `json:"outcome"`
	Value        json.RawMessage `json:"value,omitempty"`
	StandingRule *StandingRule   `json:"standing_rule,omitempty"`
	At           time.Time       `json:"at"`
	Proof        *Proof          `json:"proof,omitempty"`

	By        string    `json:"by"`
	Via       string    `json:"via"`
	Device    string    `json:"device"`
	Assurance string    `json:"assurance,omitempty"`
	Received  time.Time `json:"received"`

	// 2.0's own fields. A response to a 2027-01 Ask never has them: it is
	// kept the 2027-01 way, and translated for whoever reads it as 2.0.
	Revision int        `json:"revision,omitempty"`
	Note     string     `json:"note,omitempty"`
	Always   string     `json:"always,omitempty"`
	Until    *time.Time `json:"until,omitempty"`
	Replaces string     `json:"replaces,omitempty"`
	// Signed is the exact bytes an approval was signed over, base64url.
	Signed string `json:"signed,omitempty"`
}

// StandingRule turns one answer into a rule for future Asks of its topic.
type StandingRule struct {
	Topic string `json:"topic,omitempty"`
	Text  string `json:"text"`
}

// Proof lifts a Response to A2. Type "webauthn" is a passkey assertion
// whose challenge is base64url(SHA-256(SigningPayload)) (the PWA); type
// "device-key" is an ES256 signature over SigningPayload by a key held in a
// native app's secure hardware.
type Proof struct {
	Type      string `json:"type"`
	Signature string `json:"signature"`
	// device-key
	KeyID string `json:"key_id,omitempty"`
	// webauthn
	CredentialID      string `json:"credential_id,omitempty"`
	ClientDataJSON    string `json:"client_data_json,omitempty"`
	AuthenticatorData string `json:"authenticator_data,omitempty"`
}

// SigningPayload returns the exact bytes a device signs for a Response:
// RFC 8785 canonical JSON binding the principal, the agent, the Ask, the
// answer and the action digest. Clients must build the same bytes.
func SigningPayload(principal string, ask *Ask, r *Response) ([]byte, error) {
	var digest any
	if ask.Action != nil {
		digest = ask.Action.Digest
	}
	var value any = nil
	if len(r.Value) > 0 && !bytes.Equal(bytes.TrimSpace(r.Value), []byte("null")) {
		value = r.Value
	}
	var rule any = nil
	if r.StandingRule != nil {
		rule = r.StandingRule
	}
	var fu any = nil
	if r.FollowUp != "" {
		fu = r.FollowUp
	}
	return jcs.Marshal(map[string]any{
		"hilp":          Version,
		"purpose":       "hilp.response",
		"principal":     principal,
		"agent":         ask.Agent,
		"ask":           ask.ID,
		"follow_up":     fu,
		"response":      r.ID,
		"outcome":       r.Outcome,
		"value":         value,
		"standing_rule": rule,
		"action_digest": digest,
		"mode":          ask.Mode,
		"at":            r.At.UTC().Format(time.RFC3339),
	})
}

// DevicePayload is what a device signs to prove it holds its key (enroll), or
// what a verified device signs to vouch for a new one (verify).
func DevicePayload(version, purpose, principal, device, keyID string) ([]byte, error) {
	m := map[string]any{
		"purpose":   purpose,
		"principal": principal,
		"device":    device,
	}
	if keyID != "" {
		m["key_id"] = keyID
	}
	// 2.0 keeps the version out of bodies; 2027-01 signed it.
	if version == Version {
		m["hilp"] = Version
	}
	return jcs.Marshal(m)
}

// ValidateResponse checks a Response against the answer it replies to.
func ValidateResponse(r *Response, spec *AnswerSpec, now, expires time.Time) *Problem {
	if !ids.ValidULID(r.ID) {
		return invalid("response id must be a ULID")
	}
	if r.At.IsZero() {
		return invalid("at is required")
	}
	if r.At.After(now.Add(5 * time.Minute)) {
		return invalid("at is in the future")
	}
	if r.StandingRule != nil && (strings.TrimSpace(r.StandingRule.Text) == "" || utf8.RuneCountInString(r.StandingRule.Text) > 1000) {
		return invalid("standing_rule.text is 1 to 1000 characters")
	}
	if r.StandingRule != nil && r.StandingRule.Topic != "" && (len(r.StandingRule.Topic) > 128 || !topicRe.MatchString(r.StandingRule.Topic)) {
		return invalid("standing_rule.topic must be lower-case segments separated by /")
	}
	if r.Proof != nil && r.Proof.Type != "device-key" && r.Proof.Type != "webauthn" {
		return invalid("proof.type must be webauthn or device-key")
	}
	switch r.Outcome {
	case "answered":
		if ownAnswer(r.Value) {
			return nil
		}
		return validateValue(r.Value, spec)
	case "declined":
		var v struct {
			Text string `json:"text"`
		}
		return decodeOptional(r.Value, &v)
	case "deferred":
		var v struct {
			Until time.Time `json:"until"`
			Text  string    `json:"text"`
		}
		if p := decodeStrict(r.Value, &v); p != nil {
			return p
		}
		if !v.Until.After(now) {
			return invalid("deferred needs value.until in the future")
		}
		if !v.Until.Before(expires) {
			return invalid("value.until must be before the Ask expires")
		}
	case "question":
		var v struct {
			Text string `json:"text"`
		}
		if p := decodeStrict(r.Value, &v); p != nil {
			return p
		}
		if strings.TrimSpace(v.Text) == "" {
			return invalid("a question back needs value.text")
		}
	case "delegated":
		return &Problem{Status: 422, Code: "unsupported", Detail: "delegation is not supported by this server yet"}
	default:
		return invalid("outcome must be answered, declined, deferred or question")
	}
	return nil
}

func decodeStrict(raw json.RawMessage, v any) *Problem {
	if len(raw) == 0 {
		return invalid("value is required")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return invalid("value: %v", err)
	}
	return nil
}

func decodeOptional(raw json.RawMessage, v any) *Problem {
	if len(raw) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return nil
	}
	return decodeStrict(raw, v)
}

func checkText(text string, mode string, label string) *Problem {
	switch mode {
	case "required":
		if strings.TrimSpace(text) == "" {
			return invalid("%s needs text", label)
		}
	case "optional":
	default:
		if text != "" {
			return invalid("%s takes no text", label)
		}
	}
	if utf8.RuneCountInString(text) > 4000 {
		return invalid("text is at most 4000 characters")
	}
	return nil
}

// ownAnswer reports whether value is the person's own answer in their own
// words, {"text": "…"} alone, given in place of the answers the agent offered
// (owner, 2026-12-10: "sometimes the suggested answers don't capture what the
// answer is supposed to be"). Any answer type accepts it.
func ownAnswer(raw json.RawMessage) bool {
	var v struct {
		Text string `json:"text"`
	}
	if decodeStrict(raw, &v) != nil {
		return false
	}
	return strings.TrimSpace(v.Text) != "" && utf8.RuneCountInString(v.Text) <= 4000
}

// noteMode is how an answer treats its note (value.text). Every answer may
// carry one, because answers are often nuanced; an option with
// text: required insists on it.
func noteMode(optionText string) string {
	if optionText == "required" {
		return "required"
	}
	return "optional"
}

func validateValue(raw json.RawMessage, spec *AnswerSpec) *Problem {
	switch spec.Type {
	case "confirm":
		var v struct {
			Confirm *bool  `json:"confirm"`
			Text    string `json:"text"`
		}
		if p := decodeStrict(raw, &v); p != nil {
			return p
		}
		if v.Confirm == nil {
			return invalid("value.confirm is required")
		}
		return checkText(v.Text, "optional", "confirm")
	case "choice":
		var v struct {
			Option string `json:"option"`
			Text   string `json:"text"`
		}
		if p := decodeStrict(raw, &v); p != nil {
			return p
		}
		o := spec.option(v.Option)
		if o == nil {
			return invalid("value.option is not one of the options")
		}
		return checkText(v.Text, noteMode(o.Text), "option "+o.ID)
	case "multi":
		var v struct {
			Options []string `json:"options"`
			Text    string   `json:"text"`
		}
		if p := decodeStrict(raw, &v); p != nil {
			return p
		}
		seen := map[string]bool{}
		textMode := "optional"
		for _, id := range v.Options {
			o := spec.option(id)
			if o == nil || seen[id] {
				return invalid("value.options has an unknown or repeated option")
			}
			seen[id] = true
			if o.Text == "required" {
				textMode = "required"
			}
		}
		return checkText(v.Text, textMode, "the chosen options")
	case "text", "none":
		var v struct {
			Text string `json:"text"`
		}
		if spec.Type == "none" {
			if p := decodeOptional(raw, &v); p != nil {
				return p
			}
			return checkText(v.Text, "optional", "an acknowledgement")
		}
		if p := decodeStrict(raw, &v); p != nil {
			return p
		}
		return checkText(v.Text, "required", "the answer")
	case "done":
		var v struct {
			Done *bool  `json:"done"`
			Text string `json:"text"`
		}
		if p := decodeStrict(raw, &v); p != nil {
			return p
		}
		if v.Done == nil || !*v.Done {
			return invalid("value.done must be true")
		}
		return checkText(v.Text, "optional", "done")
	case "number":
		var v struct {
			Number *float64 `json:"number"`
			Text   string   `json:"text"`
		}
		if p := decodeStrict(raw, &v); p != nil {
			return p
		}
		if v.Number == nil || math.IsNaN(*v.Number) {
			return invalid("value.number is required")
		}
		if (spec.Min != nil && *v.Number < *spec.Min) || (spec.Max != nil && *v.Number > *spec.Max) {
			return invalid("value.number is out of range")
		}
		return checkText(v.Text, "optional", "a number")
	case "amount":
		var v struct {
			Amount   string `json:"amount"`
			Currency string `json:"currency"`
			Text     string `json:"text"`
		}
		if p := decodeStrict(raw, &v); p != nil {
			return p
		}
		if !amountRe.MatchString(v.Amount) || v.Currency != spec.Currency {
			return invalid("value is {amount: decimal string, currency: %s}", spec.Currency)
		}
		return checkText(v.Text, "optional", "an amount")
	case "date":
		var v struct {
			Date string `json:"date"`
			Text string `json:"text"`
		}
		if p := decodeStrict(raw, &v); p != nil {
			return p
		}
		if _, err := time.Parse("2006-01-02", v.Date); err != nil || !dateRe.MatchString(v.Date) {
			return invalid("value.date is YYYY-MM-DD")
		}
		return checkText(v.Text, "optional", "a date")
	case "form":
		fs, err := parseFormSchema(spec.Schema)
		if err != nil {
			return invalid("schema: %v", err)
		}
		var v struct {
			Fields map[string]json.RawMessage `json:"fields"`
			Text   string                     `json:"text"`
		}
		if p := decodeStrict(raw, &v); p != nil {
			return p
		}
		if p := validateForm(fs, v.Fields); p != nil {
			return p
		}
		return checkText(v.Text, "optional", "a form")
	default:
		// Unknown answer type: the fallback is free text.
		var v struct {
			Text string `json:"text"`
		}
		if p := decodeStrict(raw, &v); p != nil {
			return p
		}
		return checkText(v.Text, "required", "the answer")
	}
}

func validateForm(fs *FormSchema, fields map[string]json.RawMessage) *Problem {
	for name := range fields {
		if _, ok := fs.Properties[name]; !ok {
			return invalid("unknown field %q", name)
		}
	}
	for _, r := range fs.Required {
		if _, ok := fields[r]; !ok {
			return invalid("field %q is required", r)
		}
	}
	for name, raw := range fields {
		f := fs.Properties[name]
		switch f.Type {
		case "string":
			var s string
			if json.Unmarshal(raw, &s) != nil {
				return invalid("field %q is a string", name)
			}
			n := utf8.RuneCountInString(s)
			if (f.MinLength != nil && n < *f.MinLength) || (f.MaxLength != nil && n > *f.MaxLength) || n > 4000 {
				return invalid("field %q has the wrong length", name)
			}
			if len(f.Enum) > 0 && !In(s, f.Enum) {
				return invalid("field %q must be one of its enum values", name)
			}
		case "number", "integer":
			var x float64
			if json.Unmarshal(raw, &x) != nil {
				return invalid("field %q is a number", name)
			}
			if f.Type == "integer" && x != math.Trunc(x) {
				return invalid("field %q is an integer", name)
			}
			if (f.Minimum != nil && x < *f.Minimum) || (f.Maximum != nil && x > *f.Maximum) {
				return invalid("field %q is out of range", name)
			}
		case "boolean":
			var b bool
			if json.Unmarshal(raw, &b) != nil {
				return invalid("field %q is a boolean", name)
			}
		}
	}
	return nil
}
