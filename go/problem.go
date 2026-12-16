// problem.go — agent-context
// purpose: Problem + Arg wire types with exact-shape arg round-tripping
// owns: Problem struct (incl. RFC 9457 passthrough Detail/RequestID);
//
//	Arg union decode/encode (plain | {t,v} typed); severity constants
//
// works-with:
//   - codes_gen.go#CodeDef — NewProblem fills category/status/title/template
//   - build.go#NewProblem — constructor over this struct
//
// invariants: required §7.1 fields always serialize; optional fields omitted
//
//	when nil; Arg.Marshal emits the exact decoded JSON shape
//
// refreshed: 2026-12-16 api-core-0.1.0-go-cycle0
package apicore

import (
	"encoding/json"
	"fmt"
)

// ErrorCategory is the first segment of a problem code. It maps to an HTTP
// status range. See SPEC.md section 8 and the ErrorCategory union in section 15.
type ErrorCategory string

// Severity of a Problem. Only error causes partial or failure. See SPEC.md section 7.1.
type Severity string

// Problem severities. See SPEC.md sections 4 and 7.1.
const (
	SeverityError       Severity = "error"
	SeverityWarning     Severity = "warning"
	SeverityNotice      Severity = "notice"
	SeverityDeprecation Severity = "deprecation"
	SeverityTrace       Severity = "trace"
)

// Problem is one error or warning object. It extends RFC 9457 with i18n
// fields. Optional fields (template, pointer, parameter, retry_after_s,
// index) are omitted when unset; every other field is always encoded.
// See SPEC.md section 7.1 and the Problem interface in section 15.
type Problem struct {
	Type        string         `json:"type" example:"validation.too_long"`
	Code        string         `json:"code" example:"validation.too_long"`
	Category    ErrorCategory  `json:"category" enums:"request,validation,auth,permission,not_found,conflict,rate_limit,dependency,internal,batch" example:"validation"`
	Severity    Severity       `json:"severity" swaggertype:"string" enums:"error,warning,notice,deprecation,trace" example:"error"`
	Status      int            `json:"status" example:"422"`
	Title       string         `json:"title" example:"Invalid input"`
	Message     string         `json:"message" example:"name must be at most 64 characters"`
	Template    *string        `json:"template,omitempty" example:"{field} must be at most {max, number} characters"`
	Args        map[string]Arg `json:"args" swaggertype:"object"`
	Pointer     *string        `json:"pointer,omitempty" example:"/name"`
	Parameter   *string        `json:"parameter,omitempty" example:"limit"`
	Retryable   bool           `json:"retryable"`
	RetryAfterS *int           `json:"retry_after_s,omitempty" example:"30"`
	Index       *int           `json:"index,omitempty" example:"0"`

	// RFC 9457 passthrough members carried by fixtures such as
	// problem-json.json (§14.3). Not in the §15 interface; kept so a
	// decode-encode round-trip never drops them.
	Detail    *string `json:"detail,omitempty" example:"name must be at most 64 characters"`
	RequestID *string `json:"request_id,omitempty" example:"7Xq9mPz2KcB4"`
}

// Arg is one template arg value: a ref string, a plain JSON string, number,
// boolean or null, or a typed value {"t": "<type>", "v": <value>}.
// See SPEC.md sections 7.4 and 15 (the Arg union).
//
// Arg keeps the decoded JSON shape in Raw, or the typed shape in T and V.
// MarshalJSON emits the exact original JSON shape, so a decode-encode
// round-trip preserves the value byte-for-byte (modulo whitespace).
type Arg struct {
	// Raw holds a plain string, float64, bool or nil value.
	Raw any
	// T is the typed-arg discriminator: datetime, date, money, plural, ref or redacted.
	T *string
	// V is the typed-arg payload.
	V any
}

// argTyped is the wire shape of a typed arg. See SPEC.md section 15.
type argTyped struct {
	T string `json:"t"`
	V any    `json:"v"`
}

// MarshalJSON emits a typed value as {"t": ..., "v": ...} and a plain value
// with its original JSON shape.
func (a Arg) MarshalJSON() ([]byte, error) {
	if a.T != nil {
		return json.Marshal(argTyped{T: *a.T, V: a.V})
	}
	return json.Marshal(a.Raw)
}

// UnmarshalJSON accepts a plain string, number, boolean or null, a ref
// string (a string with the "ref." prefix, decoded as a plain string), or
// a typed {"t": ..., "v": ...} object.
func (a *Arg) UnmarshalJSON(b []byte) error {
	var tv argTyped
	if err := json.Unmarshal(b, &tv); err == nil && tv.T != "" {
		t := tv.T
		a.Raw, a.T, a.V = nil, &t, tv.V
		return nil
	}
	var raw any
	if err := json.Unmarshal(b, &raw); err != nil {
		return fmt.Errorf("apicore: arg is not a JSON value: %w", err)
	}
	a.Raw, a.T, a.V = raw, nil, nil
	return nil
}

// IsRef reports whether the arg is a RefString (a string in the format
// "ref.{kind}.{key}"). See SPEC.md sections 5.1 and 15.
func (a Arg) IsRef() bool {
	if a.T != nil {
		return *a.T == "ref"
	}
	s, ok := a.Raw.(string)
	return ok && len(s) > 4 && s[:4] == "ref."
}
