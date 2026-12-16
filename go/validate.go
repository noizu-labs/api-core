// validate.go — agent-context
// purpose: SPEC.md conformance validators for envelopes and problems
// owns: ValidationError; Validate (raw JSON entry point);
//
//	ValidateEnvelope (struct entry point); all conformance rules
//
// works-with:
//   - envelope.go#Envelope — decodes and inspects the wire struct
//   - problem.go#Problem — severity/category sets and PII rules
//
// invariants: every rule cites its SPEC.md section; goldens (incl. the
//
//	§16.4 "id" quirk) pass; batch ("batch<") envelopes are exempt from the
//	failure data-nil and top-level-error-issue rules (§4.1 vs §10.2)
//
// refreshed: 2026-12-16 api-core-0.1.0-go-cycle0
package apicore

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// ValidationError is one conformance violation. Rule names the check,
// Section the SPEC.md section it comes from, Message the finding.
type ValidationError struct {
	Rule    string
	Section string
	Message string
}

func (e ValidationError) Error() string {
	return fmt.Sprintf("section %s: %s: %s", e.Section, e.Rule, e.Message)
}

// severitySet is the section 7.1 severity enum.
var severitySet = map[Severity]bool{
	SeverityError:       true,
	SeverityWarning:     true,
	SeverityNotice:      true,
	SeverityDeprecation: true,
	SeverityTrace:       true,
}

// categorySet is the section 15 ErrorCategory union.
var categorySet = map[ErrorCategory]bool{
	"request":    true,
	"validation": true,
	"auth":       true,
	"permission": true,
	"not_found":  true,
	"conflict":   true,
	"rate_limit": true,
	"dependency": true,
	"internal":   true,
	"batch":      true,
}

// emailRE is the documented section 7.5 PII heuristic: an email-like
// string in a problem message, template or arg is personal data.
// Deliberately conservative; flags embedded matches.
var emailRE = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)

// rfc3339UTC is the section 3 rule 5 timestamp shape: RFC 3339 in UTC
// ("Z" or a zero offset, optional fractional seconds).
var rfc3339UTC = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]00:00)$`)

// snakeKeyRE is the section 3 rule 7 field-name shape. A single leading
// underscore is allowed for the spec-sanctioned "_cache" member (section 15).
var snakeKeyRE = regexp.MustCompile(`^_?[a-z][a-z0-9_]*$`)

// envelopeFields are the seven always-present top-level keys (section 4).
var envelopeFields = []string{"outcome", "status", "kind", "data", "pagination", "issues", "meta"}

// Validate checks a raw JSON response body against the spec. It returns
// one ValidationError per violation; nil means the body conforms. It
// performs the field-presence checks that are impossible on a decoded
// struct (a missing "issues" key and an explicit "issues": null decode the
// same), then all struct-level rules.
func Validate(raw []byte) []ValidationError {
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return []ValidationError{{Rule: "json_object", Section: "4", Message: fmt.Sprintf("body is not a JSON object: %v", err)}}
	}
	var errs []ValidationError
	for _, f := range envelopeFields {
		if _, ok := body[f]; !ok {
			errs = append(errs, ValidationError{Rule: "envelope_fields_present", Section: "4", Message: fmt.Sprintf("missing required envelope field %q", f)})
		}
	}
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		errs = append(errs, ValidationError{Rule: "json_types", Section: "4", Message: fmt.Sprintf("body does not decode into the envelope types: %v", err)})
		return errs
	}
	return append(errs, validateEnvelope(&env)...)
}

// ValidateEnvelope runs every struct-level conformance rule on a decoded
// envelope. Field presence is checked by Validate on the raw JSON; on a
// struct a nil Issues slice means the field was missing or null, which
// section 3 rule 2 forbids.
func ValidateEnvelope(env Envelope) []ValidationError {
	return validateEnvelope(&env)
}

func validateEnvelope(env *Envelope) []ValidationError {
	var errs []ValidationError
	batch := strings.HasPrefix(env.Kind, "batch<")

	// Section 4: outcome enum.
	switch env.Outcome {
	case OutcomeSuccess, OutcomePartial, OutcomeFailure:
	default:
		errs = append(errs, ValidationError{Rule: "outcome_enum", Section: "4", Message: fmt.Sprintf("outcome %q is not success|partial|failure", string(env.Outcome))})
	}

	// Section 6: outcome/status consistency.
	switch env.Outcome {
	case OutcomeSuccess:
		if !((env.Status >= 200 && env.Status <= 299) || env.Status == 304) {
			errs = append(errs, ValidationError{Rule: "outcome_status_consistency", Section: "6", Message: fmt.Sprintf("outcome success requires a 2xx or 304 status, got %d", env.Status)})
		}
	case OutcomePartial:
		if env.Status != 200 {
			errs = append(errs, ValidationError{Rule: "outcome_status_consistency", Section: "6", Message: fmt.Sprintf("outcome partial requires status 200, got %d", env.Status)})
		}
	case OutcomeFailure:
		if env.Status < 400 || env.Status > 599 {
			errs = append(errs, ValidationError{Rule: "outcome_status_consistency", Section: "6", Message: fmt.Sprintf("outcome failure requires a 4xx or 5xx status, got %d", env.Status)})
		}
	}

	// Section 4: issues must be an array (nil slice means missing or null).
	if env.Issues == nil {
		errs = append(errs, ValidationError{Rule: "issues_is_array", Section: "4", Message: "issues must be [] or a non-empty array, not missing/null"})
	}

	// Section 4: a list envelope needs a pagination object; an explicit
	// null is valid for every other kind.
	if strings.HasPrefix(env.Kind, "list<") && env.Pagination == nil {
		errs = append(errs, ValidationError{Rule: "list_pagination_present", Section: "4", Message: "a list<...> envelope must carry a pagination object"})
	}
	if env.Pagination != nil {
		errs = append(errs, validatePage(env.Pagination)...)
	}

	// Sections 4.1 and 6: failure carries no data and needs an
	// error-severity issue; batch envelopes are exempt on both (section
	// 10.1 mandates the item results in data; 10.3 names no top-level
	// problem for the all-failed case).
	if env.Outcome == OutcomeFailure && env.Data != nil && !batch {
		errs = append(errs, ValidationError{Rule: "failure_data_null", Section: "4.1", Message: "a failure envelope must carry data == null"})
	}
	if !batch && (env.Outcome == OutcomeFailure || env.Outcome == OutcomePartial) && !hasErrorSeverity(env.Issues) {
		errs = append(errs, ValidationError{Rule: "outcome_needs_error_issue", Section: "6", Message: fmt.Sprintf("outcome %s requires at least one error-severity issue", string(env.Outcome))})
	}
	// Section 6.1 rule 3: success issues carry no error severity.
	if env.Outcome == OutcomeSuccess {
		for _, p := range env.Issues {
			if p.Severity == SeverityError {
				errs = append(errs, ValidationError{Rule: "success_no_error_issue", Section: "6.1", Message: fmt.Sprintf("success issue %q has severity error", p.Code)})
			}
		}
	}

	for i := range env.Issues {
		errs = append(errs, validateProblem(&env.Issues[i])...)
	}

	// Section 3 rule 7: snake_case keys on resource maps in data.
	errs = append(errs, checkSnakeKeys(env.Data, "data")...)

	errs = append(errs, validateMeta(&env.Meta)...)
	return errs
}

// validateProblem runs the per-problem rules: severity and category enums,
// category == first code segment, type == code (section 7.2), and the
// section 7.5 PII heuristic.
func validateProblem(p *Problem) []ValidationError {
	var errs []ValidationError
	if !severitySet[p.Severity] {
		errs = append(errs, ValidationError{Rule: "severity_enum", Section: "7.1", Message: fmt.Sprintf("problem %q has unknown severity %q", p.Code, string(p.Severity))})
	}
	if !categorySet[p.Category] {
		errs = append(errs, ValidationError{Rule: "category_enum", Section: "15", Message: fmt.Sprintf("problem %q has unknown category %q", p.Code, string(p.Category))})
	}
	if c := CategoryOf(p.Code); string(p.Category) != c {
		errs = append(errs, ValidationError{Rule: "category_matches_code", Section: "7.1", Message: fmt.Sprintf("problem code %q has category %q, want %q", p.Code, string(p.Category), c)})
	}
	if p.Type != p.Code {
		errs = append(errs, ValidationError{Rule: "type_equals_code", Section: "7.2", Message: fmt.Sprintf("problem type %q must equal code %q", p.Type, p.Code)})
	}
	if p.RetryAfterS != nil && *p.RetryAfterS < 0 {
		errs = append(errs, ValidationError{Rule: "retry_after_nonneg", Section: "7.1", Message: fmt.Sprintf("problem %q has a negative retry_after_s", p.Code)})
	}
	return append(errs, piiCheck(p)...)
}

// piiCheck flags email-like personal data in message, template and args
// (section 7.5; documented heuristic).
func piiCheck(p *Problem) []ValidationError {
	var errs []ValidationError
	flag := func(where string) {
		errs = append(errs, ValidationError{Rule: "pii_email_in_problem", Section: "7.5", Message: fmt.Sprintf("problem %q carries an email-like value in %s (section 7.5: redact it or use a ref arg)", p.Code, where)})
	}
	if emailRE.MatchString(p.Message) {
		flag("message")
	}
	if p.Template != nil && emailRE.MatchString(*p.Template) {
		flag("template")
	}
	for name, a := range p.Args {
		if piiInArg(a) {
			flag("args." + name)
		}
	}
	return errs
}

func piiInArg(a Arg) bool {
	if s, ok := a.Raw.(string); ok && emailRE.MatchString(s) {
		return true
	}
	return piiInValue(a.V)
}

func piiInValue(v any) bool {
	switch t := v.(type) {
	case string:
		return emailRE.MatchString(t)
	case map[string]any:
		for _, val := range t {
			if piiInValue(val) {
				return true
			}
		}
	case []any:
		for _, val := range t {
			if piiInValue(val) {
				return true
			}
		}
	}
	return false
}

// validatePage checks the pagination field shapes (section 11.1).
func validatePage(p *Page) []ValidationError {
	var errs []ValidationError
	if p.Limit < 0 {
		errs = append(errs, ValidationError{Rule: "page_limit_nonneg", Section: "11.1", Message: fmt.Sprintf("pagination limit %d is negative", p.Limit)})
	}
	if p.Self == "" {
		errs = append(errs, ValidationError{Rule: "page_self_present", Section: "11.1", Message: "pagination self cursor is empty"})
	}
	return errs
}

// validateMeta checks request/cache shapes: required request fields, RFC
// 3339 UTC timestamps (section 3 rule 5), and the section 13.1 cache
// status enum.
func validateMeta(m *Meta) []ValidationError {
	var errs []ValidationError
	if m.Request.ID == "" {
		errs = append(errs, ValidationError{Rule: "request_id_present", Section: "12.3", Message: "meta.request.id is empty"})
	}
	errs = timestampErr(m.Request.ReceivedAt, "meta.request.received_at", errs)
	if m.Cache != nil {
		switch m.Cache.Status {
		case "hit", "miss", "partial", "stale", "revalidated", "bypass":
		default:
			errs = append(errs, ValidationError{Rule: "cache_status_enum", Section: "13.1", Message: fmt.Sprintf("meta.cache.status %q is not hit|miss|partial|stale|revalidated|bypass", m.Cache.Status)})
		}
		errs = timestampErr(m.Cache.StoredAt, "meta.cache.stored_at", errs)
		if m.Cache.ExpiresAt != nil {
			errs = timestampErr(*m.Cache.ExpiresAt, "meta.cache.expires_at", errs)
		}
	}
	return errs
}

func timestampErr(s, field string, errs []ValidationError) []ValidationError {
	if !rfc3339UTC.MatchString(s) {
		errs = append(errs, ValidationError{Rule: "rfc3339_utc", Section: "3", Message: fmt.Sprintf("%s %q is not RFC 3339 UTC", field, s)})
	}
	return errs
}

// checkSnakeKeys walks data (resource maps, batch item maps) and flags any
// field name outside snake_case (section 3 rule 7). A single leading
// underscore is allowed for the spec-sanctioned _cache member.
func checkSnakeKeys(v any, path string) []ValidationError {
	var errs []ValidationError
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if !snakeKeyRE.MatchString(k) {
				errs = append(errs, ValidationError{Rule: "snake_case_keys", Section: "3", Message: fmt.Sprintf("field %q at %s is not snake_case", k, path)})
				continue
			}
			errs = append(errs, checkSnakeKeys(val, path+"."+k)...)
		}
	case []any:
		for i, val := range t {
			errs = append(errs, checkSnakeKeys(val, fmt.Sprintf("%s[%d]", path, i))...)
		}
	}
	return errs
}
