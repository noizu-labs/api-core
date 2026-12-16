// build.go — agent-context
// purpose: envelope and problem builders for the api-core format
// owns: Option/ProblemOption constructors; One/List/Success/Partial/Failure;
//
//	FromBatch section 10.2 rollup; NewProblem catalog defaults
//
// works-with:
//   - codes_gen.go#Codes — reads catalog defaults via Lookup
//   - envelope.go#Envelope — fills the wire struct
//   - problem.go#Problem — emits problems and typed args
//
// invariants: failure carries data nil; partial/failure carry >=1 error issue;
//
//	kinds follow SPEC.md section 5.2; unknown codes error
//
// refreshed: 2026-12-17 api-core-0.2.0-go

package apicore

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"
)

// options carries the overrides that envelope builders accept.
type options struct {
	status     *int
	kind       *string
	pagination *Page
	meta       *Meta
}

// Option customizes an envelope builder.
type Option func(*options)

// WithStatus overrides the envelope status. The default is 200 for
// success/partial and 500 for failure.
func WithStatus(s int) Option { return func(o *options) { o.status = &s } }

// WithKind overrides the derived envelope kind. For List, Batch and
// FromBatch a bare kind ("user") is wrapped ("list<user>", "batch<user>");
// an already-wrapped kind ("list<any>") passes through unchanged.
func WithKind(k string) Option { return func(o *options) { o.kind = &k } }

// WithPagination sets the pagination object (lists only).
func WithPagination(p *Page) Option { return func(o *options) { o.pagination = p } }

// WithMeta replaces the whole meta object. Without it, builders use a meta
// with an empty request identity, cache null and locale en.
func WithMeta(m Meta) Option { return func(o *options) { o.meta = &m } }

func applyOptions(opts []Option) *options {
	o := &options{}
	for _, opt := range opts {
		opt(o)
	}
	return o
}

func defaultMeta() Meta {
	return Meta{Request: RequestMeta{}, Cache: nil, APIVersion: "", Locale: "en"}
}

// newRequestID generates a request id for envelopes built without WithMeta.
func newRequestID() string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "req_0000000000000000000000"
	}
	return "req_" + hex.EncodeToString(buf)
}

func finishEnvelope(o *options, outcome Outcome, defaultStatus int, kind string, data any, issues []Problem) Envelope {
	status := defaultStatus
	if o.status != nil {
		status = *o.status
	}
	if o.kind != nil {
		kind = *o.kind
	}
	if issues == nil {
		issues = []Problem{}
	}
	meta := defaultMeta()
	if o.meta != nil {
		meta = *o.meta
	}
	// Builders emit a valid envelope: stamp the request identity the
	// validator requires (SPEC.md section 12.3) when the caller did not.
	if meta.Request.ID == "" {
		meta.Request.ID = newRequestID()
	}
	if meta.Request.ReceivedAt == "" {
		meta.Request.ReceivedAt = time.Now().UTC().Format(time.RFC3339)
	}
	return Envelope{
		Outcome:    outcome,
		Status:     status,
		Kind:       kind,
		Data:       data,
		Pagination: o.pagination,
		Issues:     issues,
		Meta:       meta,
	}
}

// kindOfResource extracts the kind of one resource value: a Resource, or a
// decoded map with a "kind" key.
func kindOfResource(v any) (string, bool) {
	switch t := v.(type) {
	case Resource:
		return t.Kind, t.Kind != ""
	case *Resource:
		if t == nil {
			return "", false
		}
		return t.Kind, t.Kind != ""
	case map[string]any:
		k, ok := t["kind"].(string)
		return k, ok && k != ""
	}
	return "", false
}

// kindsOfList extracts the kinds of a list. Mixed lists return the unique
// kinds in alphabetical order (SPEC.md section 5.2).
func kindsOfList(items any) ([]string, bool) {
	switch t := items.(type) {
	case []Resource:
		return kindsFrom(func() (string, bool) {
			for i := 0; i < len(t); i++ {
				return kindOfResource(t[i])
			}
			return "", false
		}, len(t)), true
	case []any:
		kinds := make([]string, 0, len(t))
		for _, item := range t {
			k, ok := kindOfResource(item)
			if !ok {
				return nil, false
			}
			kinds = append(kinds, k)
		}
		return uniqueSorted(kinds), true
	case []map[string]any:
		kinds := make([]string, 0, len(t))
		for _, item := range t {
			k, ok := kindOfResource(item)
			if !ok {
				return nil, false
			}
			kinds = append(kinds, k)
		}
		return uniqueSorted(kinds), true
	}
	return nil, false
}

func kindsFrom(first func() (string, bool), _ int) []string {
	k, ok := first()
	if !ok {
		return nil
	}
	return []string{k}
}

func uniqueSorted(kinds []string) []string {
	seen := make(map[string]bool, len(kinds))
	out := make([]string, 0, len(kinds))
	for _, k := range kinds {
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// wrapKind wraps a bare kind ("user") as prefix<kind>; a kind that is
// already wrapped (contains "<") passes through unchanged. An empty kind
// becomes prefix<any>.
func wrapKind(prefix, k string) string {
	if k == "" {
		return prefix + "<any>"
	}
	if strings.Contains(k, "<") {
		return k
	}
	return prefix + "<" + k + ">"
}

// listKind builds a list envelope kind. An empty or unknown element list is
// list<any> unless WithKind overrides it. See SPEC.md section 5.2.
func listKind(o *options, items any) (string, error) {
	if o.kind != nil {
		return wrapKind("list", *o.kind), nil
	}
	kinds, ok := kindsOfList(items)
	if !ok || len(kinds) == 0 {
		return "list<any>", nil
	}
	return "list<" + strings.Join(kinds, ",") + ">", nil
}

// Empty builds the envelope for a response with no resource, such as a
// DELETE: success, status 200 (override with WithStatus), kind "empty",
// data null, no pagination and no issues.
func Empty(opts ...Option) (Envelope, error) {
	return finishEnvelope(applyOptions(opts), OutcomeSuccess, 200, "empty", nil, nil), nil
}

// One builds a one-resource envelope. The kind is derived from the resource
// unless WithKind overrides it. See SPEC.md sections 5.2 and 9.
func One(res any, opts ...Option) (Envelope, error) {
	o := applyOptions(opts)
	kind := ""
	if o.kind != nil {
		kind = *o.kind
	} else if k, ok := kindOfResource(res); ok {
		kind = k
	} else {
		return Envelope{}, fmt.Errorf("apicore: One cannot derive a resource kind; pass WithKind")
	}
	return finishEnvelope(o, OutcomeSuccess, 200, kind, res, nil), nil
}

// List builds a list envelope with the given pagination. The kind is
// derived from the items (list<kind>, or list<kind1,kind2> in alphabetical
// order for a mixed list). See SPEC.md sections 5.2 and 11.
func List(items any, page *Page, opts ...Option) (Envelope, error) {
	o := applyOptions(opts)
	if page == nil && o.pagination != nil {
		page = o.pagination
	}
	kind, err := listKind(o, items)
	if err != nil {
		return Envelope{}, err
	}
	o.pagination = page
	o.kind = nil // kind is already resolved (and wrapped) above
	return finishEnvelope(o, OutcomeSuccess, 200, kind, items, nil), nil
}

// Success builds a success envelope (status 200 unless WithStatus). See
// SPEC.md section 6.
func Success(kind string, data any, issues []Problem, opts ...Option) (Envelope, error) {
	for _, p := range issues {
		if p.Severity == SeverityError {
			return Envelope{}, fmt.Errorf("apicore: a success envelope cannot carry an error-severity issue (%s)", p.Code)
		}
	}
	return finishEnvelope(applyOptions(opts), OutcomeSuccess, 200, kind, data, issues), nil
}

// Partial builds a partial envelope (status 200 unless WithStatus). It
// requires at least one error-severity issue. See SPEC.md section 6.
func Partial(kind string, data any, issues []Problem, opts ...Option) (Envelope, error) {
	if !hasErrorSeverity(issues) {
		return Envelope{}, fmt.Errorf("apicore: a partial envelope needs at least one error-severity issue (SPEC.md section 6)")
	}
	return finishEnvelope(applyOptions(opts), OutcomePartial, 200, kind, data, issues), nil
}

// Failure builds a failure envelope. The status is WithStatus when given,
// else the first error-severity issue's status, else 500. data must be nil: a failure carries no data.
// It requires at least one error-severity issue. See SPEC.md section 6.
func Failure(kind string, data any, issues []Problem, opts ...Option) (Envelope, error) {
	if data != nil {
		return Envelope{}, fmt.Errorf("apicore: a failure envelope must carry data == null (SPEC.md sections 4.1 and 6)")
	}
	if !hasErrorSeverity(issues) {
		return Envelope{}, fmt.Errorf("apicore: a failure envelope needs at least one error-severity issue (SPEC.md section 6)")
	}
	o := applyOptions(opts)
	status := 500
	if o.status != nil {
		status = *o.status
	} else {
		// No explicit status: use the first error-severity issue's status.
		for _, p := range issues {
			if p.Severity == SeverityError {
				if p.Status > 0 {
					status = p.Status
				}
				break
			}
		}
	}
	return finishEnvelope(o, OutcomeFailure, status, kind, nil, issues), nil
}

func hasErrorSeverity(issues []Problem) bool {
	for _, p := range issues {
		if p.Severity == SeverityError {
			return true
		}
	}
	return false
}

// FromBatch builds the envelope for a batch: one result item per request
// item, with the section 10.2 outcome rollup.
//
//   - all items succeeded: success, status 200.
//   - some items failed: partial, status 200, plus one batch.partial_failure
//     problem with {"failed": n, "total": m} args (SPEC.md section 10.3).
//   - all items failed: failure with the shared item status, or 422 when the
//     item statuses differ. Data stays the []BatchItem array (section 10.1
//     mandates one result item per request item) — the agreed cross-language
//     reading of the section 4.1 vs 10.2 tension, and validators exempt
//     batch envelopes from the failure data-nil and top-level-error rules.
func FromBatch(items []BatchItem, opts ...Option) (Envelope, error) {
	o := applyOptions(opts)
	if len(items) == 0 {
		return Envelope{}, fmt.Errorf("apicore: a batch needs at least one item")
	}
	failed := 0
	total := len(items)
	statusSet := make(map[int]bool)
	var kinds []string
	for _, item := range items {
		if item.Outcome == ItemOutcomeFailure {
			failed++
		}
		statusSet[item.Status] = true
		// Kinds come from every item that carries data; failed items
		// (data null) are skipped. Mixed kinds are the sorted union.
		if item.Data != nil {
			if k, ok := kindOfResource(item.Data); ok {
				kinds = append(kinds, k)
			}
		}
	}
	kind := strings.Join(uniqueSorted(kinds), ",")
	if o.kind != nil {
		kind = *o.kind
	}

	issues := []Problem{}
	var outcome Outcome
	var status int
	var data any = items
	switch {
	case failed == 0:
		outcome, status = OutcomeSuccess, 200
	case failed == total:
		outcome = OutcomeFailure
		if len(statusSet) == 1 {
			for s := range statusSet {
				status = s
			}
		} else {
			status = 422
		}
	default:
		outcome, status = OutcomePartial, 200
		problem, err := partialFailureProblem(failed, total)
		if err != nil {
			return Envelope{}, err
		}
		issues = append(issues, problem)
	}
	if o.status != nil {
		status = *o.status
	}
	o.kind = nil // kind is resolved (and wrapped) here
	return finishEnvelope(o, outcome, status, wrapKind("batch", kind), data, issues), nil
}

// partialFailureProblem builds the batch.partial_failure problem with the
// failed and total counts in args. See SPEC.md section 10.3.
func partialFailureProblem(failed, total int) (Problem, error) {
	def, ok := Lookup("batch.partial_failure")
	if !ok {
		return Problem{}, fmt.Errorf("apicore: batch.partial_failure is missing from the catalog")
	}
	message := fmt.Sprintf("%d of %d items failed", failed, total)
	problem := Problem{
		Type:      "batch.partial_failure",
		Code:      "batch.partial_failure",
		Category:  ErrorCategory(def.Category),
		Severity:  SeverityError,
		Status:    def.DefaultStatus,
		Title:     def.Title,
		Message:   message,
		Args:      map[string]Arg{"failed": {Raw: failed}, "total": {Raw: total}},
		Retryable: def.Retryable != nil && *def.Retryable,
	}
	if def.Template != nil {
		t := *def.Template
		problem.Template = &t
	}
	return problem, nil
}

// Batch is an alias for FromBatch: it builds the batch envelope and applies
// the section 10.2 rollup.
func Batch(items []BatchItem, opts ...Option) (Envelope, error) {
	return FromBatch(items, opts...)
}

// ProblemOption customizes NewProblem.
type ProblemOption func(*problemOptions)

type problemOptions struct {
	severity    *Severity
	message     *string
	template    *string
	args        map[string]Arg
	pointer     *string
	parameter   *string
	retryable   *bool
	retryAfterS *int
	index       *int
	status      *int
}

// WithSeverity overrides the default severity (error).
func WithSeverity(s Severity) ProblemOption { return func(o *problemOptions) { o.severity = &s } }

// WithMessage sets the rendered message. The default is the catalog title.
func WithMessage(m string) ProblemOption { return func(o *problemOptions) { o.message = &m } }

// WithTemplate overrides the catalog template.
func WithTemplate(t string) ProblemOption { return func(o *problemOptions) { o.template = &t } }

// WithArgs sets the template args. The default is {}.
func WithArgs(args map[string]Arg) ProblemOption { return func(o *problemOptions) { o.args = args } }

// WithPointer sets the JSON Pointer to the request body field.
func WithPointer(p string) ProblemOption { return func(o *problemOptions) { o.pointer = &p } }

// WithParameter sets the query parameter or header that caused the problem.
func WithParameter(p string) ProblemOption { return func(o *problemOptions) { o.parameter = &p } }

// WithRetryable overrides the catalog retryable value.
func WithRetryable(b bool) ProblemOption { return func(o *problemOptions) { o.retryable = &b } }

// WithRetryAfterS sets the seconds before the client can retry.
func WithRetryAfterS(s int) ProblemOption { return func(o *problemOptions) { o.retryAfterS = &s } }

// WithIndex sets the batch item index that the problem applies to.
func WithIndex(i int) ProblemOption { return func(o *problemOptions) { o.index = &i } }

// WithStatus overrides the catalog default HTTP status.
func WithProblemStatus(s int) ProblemOption { return func(o *problemOptions) { o.status = &s } }

// NewProblem builds a Problem from a catalog code. The category, status,
// retryable, title and template default to the catalog values. It returns
// an error for a code that is not in the catalog: clients and translators
// key on codes, so an unknown code is a bug (SPEC.md section 7.2).
func NewProblem(code string, opts ...ProblemOption) (Problem, error) {
	def, ok := Lookup(code)
	if !ok {
		return Problem{}, fmt.Errorf("apicore: unknown problem code %q: add it to catalog/codes.json", code)
	}
	o := &problemOptions{}
	for _, opt := range opts {
		opt(o)
	}
	severity := SeverityError
	if o.severity != nil {
		severity = *o.severity
	}
	message := def.Title
	if o.message != nil {
		message = *o.message
	}
	status := def.DefaultStatus
	if o.status != nil {
		status = *o.status
	}
	retryable := def.Retryable != nil && *def.Retryable
	if o.retryable != nil {
		retryable = *o.retryable
	}
	args := o.args
	if args == nil {
		args = map[string]Arg{}
	}
	p := Problem{
		Type:        code,
		Code:        code,
		Category:    ErrorCategory(def.Category),
		Severity:    severity,
		Status:      status,
		Title:       def.Title,
		Message:     message,
		Args:        args,
		Retryable:   retryable,
		RetryAfterS: o.retryAfterS,
		Index:       o.index,
		Pointer:     o.pointer,
		Parameter:   o.parameter,
	}
	if o.template != nil {
		p.Template = o.template
	} else if def.Template != nil {
		t := *def.Template
		p.Template = &t
	}
	return p, nil
}
