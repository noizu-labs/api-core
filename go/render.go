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
	allow    []string
	link     *string // base URL for the Link header; "" = the request URL
	cdnKey   string  // "Surrogate-Key" or "Cache-Tag"
	cdnTags  []string

	// 0.4 cache overrides (contract section 7).
	cacheMeta   *CacheMeta
	hasMeta     bool // WithCacheMeta or WithoutCacheMeta was given
	noSurrogate bool
}

// WithLinkHeader makes WriteEnvelope emit an RFC 8288 Link header built from
// the envelope's pagination (SPEC 11.4). baseURL is the list URL, query
// included; "" means the request's own path and query. Nothing is sent when
// the page has neither next nor prev.
func WithLinkHeader(baseURL string) WriteOption {
	return func(o *writeOptions) { o.link = &baseURL }
}

// WithSurrogateKeys emits Surrogate-Key from vtags (unversioned entity:id
// tags, space-separated) for the CDN, even when vtags are not in the body
// (SPEC 13.2). It applies to envelope and problem+json responses.
func WithSurrogateKeys(vtags []string) WriteOption {
	return func(o *writeOptions) { o.cdnKey, o.cdnTags = "Surrogate-Key", vtags }
}

// WithCacheTag is WithSurrogateKeys for CDNs that read Cache-Tag
// (comma-separated, no spaces).
func WithCacheTag(vtags []string) WriteOption {
	return func(o *writeOptions) { o.cdnKey, o.cdnTags = "Cache-Tag", vtags }
}

// WithAllow sets the Allow response header from the method list, emitted
// as "GET, POST". Use it on 405 responses. It applies to both envelope and
// problem+json responses written through Respond.
func WithAllow(methods ...string) WriteOption {
	return func(o *writeOptions) { o.allow = methods }
}

// WithCacheMeta sets meta.cache to m, beating the handler's value and the
// scope's aggregate. A nil m behaves like WithoutCacheMeta.
func WithCacheMeta(m *CacheMeta) WriteOption {
	return func(o *writeOptions) { o.cacheMeta, o.hasMeta = m, true }
}

// WithoutCacheMeta forces meta.cache to null.
func WithoutCacheMeta() WriteOption {
	return func(o *writeOptions) { o.cacheMeta, o.hasMeta = nil, true }
}

// WithoutSurrogateKeys suppresses the Surrogate-Key header the CacheScope
// would otherwise emit. An explicit WithSurrogateKeys/WithCacheTag still wins.
func WithoutSurrogateKeys() WriteOption {
	return func(o *writeOptions) { o.noSurrogate = true }
}

// scopeOf returns the request's CacheScope, if any.
func scopeOf(r *http.Request) *CacheScope {
	if r == nil {
		return nil
	}
	s, _ := CacheScopeFrom(r.Context())
	return s
}

// withCacheMeta returns env, or a shallow copy whose meta.cache follows the
// section 7 precedence: option, WithoutCacheMeta, handler value, scope
// aggregate, unchanged. Explicit options apply without a scope; the
// aggregate needs one.
func (o *writeOptions) withCacheMeta(r *http.Request, env *Envelope) *Envelope {
	var meta *CacheMeta
	switch {
	case o.hasMeta:
		meta = o.cacheMeta
	case env.Meta.Cache != nil:
		return env
	default:
		s := scopeOf(r)
		if s == nil {
			return env
		}
		entries := s.Entries()
		if len(entries) == 0 {
			return env
		}
		agg, err := AggregateCache(entries, CacheOptions{Now: s.cache.now(), Vtags: s.diag.Vtags})
		if err != nil {
			return env
		}
		meta = agg
	}
	cp := *env
	cp.Meta.Cache = meta
	return &cp
}

// autoSurrogate emits Surrogate-Key from the scope's recorded vtags unless
// suppressed or an explicit option was given.
func (o *writeOptions) autoSurrogate(h http.Header, r *http.Request) {
	s := scopeOf(r)
	if s == nil || o.noSurrogate || o.cdnKey != "" {
		return
	}
	if v := SurrogateKeyHeader(vtagsOf(s.Entries())); v != "" {
		h.Set("Surrogate-Key", v)
	}
}

// vary is the Vary value: the 0.1 base plus the scope's diagnostic headers.
func varyFor(r *http.Request) string {
	s := scopeOf(r)
	if s == nil || len(s.diag.Vary) == 0 {
		return varyHeader
	}
	return varyHeader + ", " + strings.Join(s.diag.Vary, ", ")
}

func (o *writeOptions) apply(h http.Header) {
	if len(o.allow) > 0 {
		h.Set("Allow", strings.Join(o.allow, ", "))
	}
	if o.cdnKey != "" {
		v := SurrogateKeyHeader(o.cdnTags)
		if o.cdnKey == "Cache-Tag" {
			v = CacheTagHeader(o.cdnTags)
		}
		if v != "" {
			h.Set(o.cdnKey, v)
		}
	}
}

func (o *writeOptions) applyLink(h http.Header, r *http.Request, env *Envelope) {
	if o.link == nil || env.Pagination == nil {
		return
	}
	base := *o.link
	if base == "" && r != nil && r.URL != nil {
		base = r.URL.RequestURI()
	}
	if v := LinkHeader(base, env.Pagination); v != "" {
		h.Set("Link", v)
	}
}

func newWriteOptions(opts []WriteOption) *writeOptions {
	o := &writeOptions{}
	for _, opt := range opts {
		opt(o)
	}
	return o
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
	o := newWriteOptions(opts)
	env = o.withCacheMeta(r, env)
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
	o.apply(h)
	o.autoSurrogate(h, r)
	o.applyLink(h, r, env)
	h.Set("Vary", varyFor(r))
	h.Set("X-Request-Id", env.Meta.Request.ID)
	w.WriteHeader(env.Status)
	defer stopForEnvelope(r, env)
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
	return negotiateProblem(w, r, env, &writeOptions{})
}

func negotiateProblem(w http.ResponseWriter, r *http.Request, env *Envelope, o *writeOptions) (bool, error) {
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
	o.apply(h)
	o.autoSurrogate(h, r)
	h.Set("Vary", varyFor(r))
	h.Set("X-Request-Id", env.Meta.Request.ID)
	w.WriteHeader(env.Status)
	defer stopForEnvelope(r, env)
	if _, err := w.Write(raw); err != nil {
		return true, fmt.Errorf("apicore: write problem body: %w", err)
	}
	return true, nil
}

// Respond writes one response: NegotiateProblem first, WriteEnvelope when
// negotiation declines. This is the single call site for handlers.
func Respond(w http.ResponseWriter, r *http.Request, env *Envelope, opts ...WriteOption) error {
	handled, err := negotiateProblem(w, r, env, newWriteOptions(opts))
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

// WriteNotModified writes a 304 response with no body. Headers: ETag (quoted
// when etag is not already), X-Request-Id, and the same Vary value the
// envelope responses use. No Content-Type is set. The request id is the
// identity the middleware attached, else the X-Request-Id already on the
// response, else the request header.
func WriteNotModified(w http.ResponseWriter, r *http.Request, etag string) {
	h := w.Header()
	h.Del("Content-Type")
	h.Set("ETag", quoteETag(etag))
	h.Set("Vary", varyHeader)
	id := ""
	if ident, ok := FromContext(r.Context()); ok {
		id = ident.ID
	}
	if id == "" {
		id = h.Get("X-Request-Id")
	}
	if id == "" {
		id = r.Header.Get("X-Request-Id")
	}
	if id != "" {
		h.Set("X-Request-Id", id)
	}
	w.WriteHeader(http.StatusNotModified)
	if o := observationFrom(r.Context()); o != nil {
		o.stop(r.Context(), http.StatusNotModified, OutcomeSuccess, "", nil)
	}
}

// ETagMatches reports whether an If-None-Match header value matches the
// resource version. It handles "*", comma-separated lists, the W/ weak
// prefix and quotes; version may be quoted or bare.
func ETagMatches(ifNoneMatch, version string) bool {
	want := unquoteETag(version)
	for _, part := range strings.Split(ifNoneMatch, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if part == "*" {
			return true
		}
		if unquoteETag(part) == want {
			return true
		}
	}
	return false
}

func unquoteETag(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "W/")
	return strings.Trim(s, `"`)
}

func quoteETag(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, `"`) || strings.HasPrefix(s, "W/") {
		return s
	}
	return `"` + s + `"`
}
