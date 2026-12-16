// render.go — agent-context
// purpose: net/http envelope writer + application/problem+json negotiation
// owns: WriteEnvelope, NegotiateProblem, Respond, WriteOption/WithLocation;
//
//	header derivation (ETag, Retry-After, Deprecation, Vary, X-Request-Id)
//
// works-with:
//   - envelope.go#Envelope — the body marshalled here
//   - problem.go#Problem — first error issue becomes the problem+json body
//   - meta.go#Meta — Content-Language, request id
//   - resource.go#Resource — ETag version source
//
// invariants: all headers set BEFORE WriteHeader; success/partial never
//
//	negotiate (SPEC.md section 14.3 rule 5); Vary order
//	"Accept, Accept-Language, Authorization" (section 14.3 example)
//
// refreshed: 2026-12-16 api-core-0.1.0-go-nethttp
package apicore

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// varyHeader is the canonical Vary value. SPEC.md section 14.3 sends
// "Vary: Accept, Accept-Language, Authorization" on every response.
const varyHeader = "Accept, Accept-Language, Authorization"

// WriteOption customizes WriteEnvelope. It exists so callers can pass
// headers the Envelope itself cannot express.
type WriteOption func(*writeOptions)

type writeOptions struct {
	location *string
}

// WithLocation sets the Location response header (POST create / async
// operation, SPEC.md sections 9.2 and 14).
func WithLocation(loc string) WriteOption {
	return func(o *writeOptions) { o.location = &loc }
}

// WriteEnvelope marshals env as JSON and writes it with the headers the
// SPEC.md section 14 table requires: Content-Type application/json,
// Content-Language from meta.locale, ETag from the resource version when
// data carries one, Retry-After from the first issue with retry_after_s
// (section 8.1 rule 2), Deprecation when a deprecation-severity issue
// carries an args "date", Vary and X-Request-Id. Headers are written
// before WriteHeader; the status comes from env.Status.
func WriteEnvelope(w http.ResponseWriter, r *http.Request, env *Envelope, opts ...WriteOption) error {
	o := &writeOptions{}
	for _, opt := range opts {
		opt(o)
	}
	body, err := json.Marshal(env)
	if err != nil {
		return fmt.Errorf("apicore: marshal envelope: %w", err)
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	if env.Meta.Locale != "" {
		h.Set("Content-Language", env.Meta.Locale)
	}
	if version, ok := resourceVersion(env.Data); ok && version != "" {
		h.Set("ETag", `"`+version+`"`)
	}
	if o.location != nil {
		h.Set("Location", *o.location)
	}
	if secs, ok := firstRetryAfter(env.Issues); ok {
		h.Set("Retry-After", strconv.Itoa(secs))
	}
	if date, ok := deprecationDate(env.Issues); ok {
		h.Set("Deprecation", date)
	}
	h.Set("Vary", varyHeader)
	h.Set("X-Request-Id", env.Meta.Request.ID)
	w.WriteHeader(env.Status)
	if _, err := w.Write(body); err != nil {
		return fmt.Errorf("apicore: write envelope body: %w", err)
	}
	return nil
}

// NegotiateProblem implements SPEC.md section 14.3: when the request is a
// failure AND Accept contains application/problem+json but not
// application/json, it writes the FIRST error-severity issue as one
// RFC 9457 Problem object with detail (= message) and request_id added,
// Content-Type application/problem+json, and returns true. Success and
// partial always return false (rule 5). Rule 6 (add Accept to Vary) holds
// for every response, so it is set unconditionally in both writers.
func NegotiateProblem(w http.ResponseWriter, r *http.Request, env *Envelope) (bool, error) {
	if env.Outcome != OutcomeFailure {
		return false, nil
	}
	accept := r.Header.Get("Accept")
	if !containsToken(accept, "application/problem+json") || containsToken(accept, "application/json") {
		return false, nil
	}
	p, ok := firstErrorIssue(env.Issues)
	if !ok {
		// A failure envelope without an error issue violates SPEC.md
		// section 6.1; fall back to the envelope rather than emit an
		// empty problem.
		return false, nil
	}
	body := p
	msg := p.Message
	body.Detail = &msg
	reqID := env.Meta.Request.ID
	body.RequestID = &reqID
	raw, err := json.Marshal(body)
	if err != nil {
		return true, fmt.Errorf("apicore: marshal problem: %w", err)
	}
	h := w.Header()
	h.Set("Content-Type", "application/problem+json")
	if env.Meta.Locale != "" {
		h.Set("Content-Language", env.Meta.Locale)
	}
	h.Set("Vary", varyHeader)
	h.Set("X-Request-Id", env.Meta.Request.ID)
	w.WriteHeader(env.Status)
	if _, err := w.Write(raw); err != nil {
		return true, fmt.Errorf("apicore: write problem body: %w", err)
	}
	return true, nil
}

// Respond writes one response: NegotiateProblem first, WriteEnvelope when
// negotiation declines. This is the single call site for handlers.
func Respond(w http.ResponseWriter, r *http.Request, env *Envelope, opts ...WriteOption) error {
	handled, err := NegotiateProblem(w, r, env)
	if err != nil || handled {
		return err
	}
	return WriteEnvelope(w, r, env, opts...)
}

// firstErrorIssue returns the first issue with severity error. SPEC.md
// section 14.3 rule 2.
func firstErrorIssue(issues []Problem) (Problem, bool) {
	for _, p := range issues {
		if p.Severity == SeverityError {
			return p, true
		}
	}
	return Problem{}, false
}

// firstRetryAfter returns retry_after_s from the first issue carrying it.
// SPEC.md section 8.1 rule 2 pairs it with the 429/503 response.
func firstRetryAfter(issues []Problem) (int, bool) {
	for _, p := range issues {
		if p.RetryAfterS != nil {
			return *p.RetryAfterS, true
		}
	}
	return 0, false
}

// deprecationDate returns the Deprecation header value when an issue has
// severity deprecation and carries an args "date"; the header is omitted
// (SPEC.md section 14) when the arg is absent.
func deprecationDate(issues []Problem) (string, bool) {
	for _, p := range issues {
		if p.Severity != SeverityDeprecation {
			continue
		}
		arg, ok := p.Args["date"]
		if !ok {
			continue
		}
		if arg.T != nil {
			if s, ok := arg.V.(string); ok {
				return s, true
			}
			return "", false
		}
		if s, ok := arg.Raw.(string); ok {
			return s, true
		}
	}
	return "", false
}

// resourceVersion extracts the resource version for the ETag header. Data
// holds a decoded value; the version is found for a Resource, a
// *Resource, or any value whose JSON decodes into a Resource with a
// non-empty version (SPEC.md section 14: ETag on "responses with one
// resource").
func resourceVersion(data any) (string, bool) {
	switch t := data.(type) {
	case Resource:
		return t.Version, true
	case *Resource:
		if t == nil {
			return "", false
		}
		return t.Version, true
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return "", false
	}
	var res Resource
	if err := json.Unmarshal(raw, &res); err != nil || res.Version == "" {
		return "", false
	}
	return res.Version, true
}

// containsToken reports whether the Accept header value contains the
// media type. Media-type parameters are stripped before the comparison,
// so "application/json;charset=utf-8" counts as application/json.
func containsToken(accept, token string) bool {
	for _, part := range splitHeader(accept) {
		if p := stripParams(part); p == token {
			return true
		}
	}
	return false
}

// stripParams removes a ";type/subtype parameters" suffix, keeping the
// bare type/subtype.
func stripParams(mt string) string {
	if i := strings.IndexByte(mt, ';'); i >= 0 {
		return strings.TrimRight(mt[:i], " \t")
	}
	return mt
}

// splitHeader lowercases and trims a comma-separated header value.
func splitHeader(v string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(v); i++ {
		if i == len(v) || v[i] == ',' {
			part := trimOWS(v[start:i])
			if part != "" {
				out = append(out, lower(part))
			}
			start = i + 1
		}
	}
	return out
}

func trimOWS(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t') {
		s = s[:len(s)-1]
	}
	return s
}

func lower(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}
