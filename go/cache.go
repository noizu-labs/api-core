// cache.go — agent-context
// purpose: §4 (contract 0.3) cache metadata builders; the library never caches
// owns: CacheEntry, CacheOptions, AggregateCache, ItemCache, WithItemCache,
//
//	Diagnostics, CacheDiagnostics, Vtag, FormatVtag, ParseVtag, SurrogateKeys
//
// works-with:
//   - meta.go#CacheMeta — the output type
//   - render.go#WithSurrogateKeys — emits the CDN header from vtags
//
// invariants: strings (stored_at, expires_at) are echoed verbatim, parsed
//
//	only to compare; age_s floors and clamps at 0; sets sorted + unique
//
// refreshed: 2026-12-17 api-core-0.3.0-go
package apicore

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// CacheEntry describes one cache read. StoredAt and ExpiresAt are RFC 3339
// strings, echoed to the output unchanged.
type CacheEntry struct {
	Status          string
	Layer           string
	StoredAt        string
	ExpiresAt       *string
	TTLS            *int
	Invalidation    []string
	OriginRequestID string
	Vtags           []string
}

// CacheOptions configures AggregateCache and ItemCache. A zero Now means
// time.Now(). Vtags includes the vtags list in the output.
type CacheOptions struct {
	Now   time.Time
	Vtags bool
}

func parseCacheTime(field, s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("apicore: cache entry %s %q is not RFC 3339: %w", field, s, err)
	}
	return t, nil
}

func sortedUnique(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := []string{}
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// AggregateCache folds entries into one CacheMeta (contract section 4.1):
// equal statuses stay, otherwise "partial"; layers joined with "+"; the
// oldest stored_at and its origin_request_id; the earliest expires_at and
// smallest ttl_s; the union of invalidation (and vtags when requested). It
// returns nil for an empty list and an error for an unparseable timestamp.
func AggregateCache(entries []CacheEntry, opts CacheOptions) (*CacheMeta, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	status := entries[0].Status
	var layers, inval, vtags []string
	seenLayer := map[string]bool{}
	oldest := 0
	var oldestAt time.Time
	var expires *string
	var expiresAt time.Time
	var ttl *int
	for i, e := range entries {
		if e.Status != status {
			status = CacheStatusPartial
		}
		if !seenLayer[e.Layer] {
			seenLayer[e.Layer] = true
			layers = append(layers, e.Layer)
		}
		at, err := parseCacheTime("stored_at", e.StoredAt)
		if err != nil {
			return nil, err
		}
		if i == 0 || at.Before(oldestAt) {
			oldest, oldestAt = i, at
		}
		if e.ExpiresAt != nil {
			ex, err := parseCacheTime("expires_at", *e.ExpiresAt)
			if err != nil {
				return nil, err
			}
			if expires == nil || ex.Before(expiresAt) {
				s := *e.ExpiresAt
				expires, expiresAt = &s, ex
			}
		}
		if e.TTLS != nil && (ttl == nil || *e.TTLS < *ttl) {
			v := *e.TTLS
			ttl = &v
		}
		inval = append(inval, e.Invalidation...)
		vtags = append(vtags, e.Vtags...)
	}
	age := int(now.Sub(oldestAt) / time.Second)
	if now.Sub(oldestAt) < 0 || age < 0 {
		age = 0
	}
	m := &CacheMeta{
		Status:          status,
		Layer:           strings.Join(layers, "+"),
		StoredAt:        entries[oldest].StoredAt,
		ExpiresAt:       expires,
		TTLS:            ttl,
		AgeS:            age,
		Invalidation:    sortedUnique(inval),
		OriginRequestID: entries[oldest].OriginRequestID,
	}
	if opts.Vtags {
		if v := sortedUnique(vtags); len(v) > 0 {
			m.Vtags = v
		}
	}
	return m, nil
}

// ItemCache builds the per-item _cache object from one entry.
func ItemCache(entry CacheEntry, opts CacheOptions) (*CacheMeta, error) {
	return AggregateCache([]CacheEntry{entry}, opts)
}

// WithItemCache returns copies of items with "_cache" added; items[i] gets
// entries[i]. The lengths must match. The input maps are not modified.
func WithItemCache(items []map[string]any, entries []CacheEntry, opts CacheOptions) ([]map[string]any, error) {
	if len(items) != len(entries) {
		return nil, fmt.Errorf("apicore: WithItemCache: %d items but %d cache entries", len(items), len(entries))
	}
	out := make([]map[string]any, len(items))
	for i, it := range items {
		c, err := ItemCache(entries[i], opts)
		if err != nil {
			return nil, err
		}
		cp := make(map[string]any, len(it)+1)
		for k, v := range it {
			cp[k] = v
		}
		cp["_cache"] = c
		out[i] = cp
	}
	return out, nil
}

// Diagnostics is what the caller asked to see about the cache (SPEC 13.2-13.4).
type Diagnostics struct {
	Items  bool
	Vtags  bool
	Bypass bool
	// Vary lists the request headers the response now varies on; never nil.
	Vary []string
}

// DiagnosticsOption customizes CacheDiagnostics.
type DiagnosticsOption func(*diagOptions)

type diagOptions struct{ allowVtags, allowBypass bool }

// WithAllowVtags lets the caller request vtags in the body (default false).
func WithAllowVtags(b bool) DiagnosticsOption { return func(o *diagOptions) { o.allowVtags = b } }

// WithAllowBypass lets Cache-Control: no-cache request a bypass (default true).
func WithAllowBypass(b bool) DiagnosticsOption { return func(o *diagOptions) { o.allowBypass = b } }

// CacheDiagnostics reads include=cache.items|cache.vtags, X-Cache-Diagnostic
// and Cache-Control: no-cache from r (contract section 4.2).
func CacheDiagnostics(r *http.Request, opts ...DiagnosticsOption) Diagnostics {
	o := &diagOptions{allowBypass: true}
	for _, opt := range opts {
		opt(o)
	}
	d := Diagnostics{Vary: []string{}}
	if r == nil {
		return d
	}
	var includes []string
	if r.URL != nil {
		for _, v := range r.URL.Query()["include"] {
			for _, part := range strings.Split(v, ",") {
				includes = append(includes, strings.TrimSpace(part))
			}
		}
	}
	has := func(want string) bool {
		for _, s := range includes {
			if s == want {
				return true
			}
		}
		return false
	}
	diagHeader := r.Header.Values("X-Cache-Diagnostic")
	headerItems := false
	for _, v := range diagHeader {
		if strings.EqualFold(strings.TrimSpace(v), "items") {
			headerItems = true
		}
	}
	d.Items = has("cache.items") || headerItems
	d.Vtags = o.allowVtags && has("cache.vtags")
	if o.allowBypass {
		for _, v := range r.Header.Values("Cache-Control") {
			for _, dir := range strings.Split(v, ",") {
				if strings.EqualFold(strings.TrimSpace(dir), "no-cache") {
					d.Bypass = true
				}
			}
		}
	}
	if len(diagHeader) > 0 {
		d.Vary = append(d.Vary, "X-Cache-Diagnostic")
	}
	if d.Bypass {
		d.Vary = append(d.Vary, "Cache-Control")
	}
	return d
}

// Vtag is a parsed version tag.
type Vtag struct {
	Entity string
	ID     string
	// Version is the integer version for digit-only versions, 0 for decimal ones.
	Version int
	// VersionText is the exact version text (authoritative), e.g. "5" or "1748000000000.1".
	VersionText string
}

// FormatVtag renders entity:id@v<version>.
func FormatVtag(entity, id string, version int) string {
	return entity + ":" + id + "@v" + strconv.Itoa(version)
}

// validVtagVersion reports whether s matches [0-9]+(\.[0-9]+)?.
func validVtagVersion(s string) bool {
	whole, frac, dot := strings.Cut(s, ".")
	digits := func(d string) bool { return d != "" && strings.Trim(d, "0123456789") == "" }
	return digits(whole) && (!dot || digits(frac))
}

// FormatVtagText renders entity:id@v<versionText> verbatim; versionText must
// match [0-9]+(\.[0-9]+)? (a decimal version such as "1748000000000.1").
func FormatVtagText(entity, id, versionText string) (string, error) {
	if !validVtagVersion(versionText) {
		return "", fmt.Errorf("apicore: %q is not a vtag version ([0-9]+(.[0-9]+)?)", versionText)
	}
	return entity + ":" + id + "@v" + versionText, nil
}

// ParseVtag splits entity:id@v<version>. The entity is the text before the
// first ":", the version the text after the last "@v" (digits, optionally "." and more digits), the id what lies
// between; all three must be present.
func ParseVtag(tag string) (Vtag, error) {
	bad := func() (Vtag, error) {
		return Vtag{}, fmt.Errorf("apicore: %q is not a vtag (entity:id@v<version>)", tag)
	}
	at := strings.LastIndex(tag, "@v")
	colon := strings.IndexByte(tag, ':')
	if at < 0 || colon <= 0 || colon+1 >= at {
		return bad()
	}
	text := tag[at+2:]
	if !validVtagVersion(text) {
		return bad()
	}
	v := 0
	if !strings.Contains(text, ".") {
		n, err := strconv.Atoi(text)
		if err != nil {
			return bad()
		}
		v = n
	}
	return Vtag{Entity: tag[:colon], ID: tag[colon+1 : at], Version: v, VersionText: text}, nil
}

// SurrogateKeys returns the unversioned tags (entity:id), unique and sorted.
// Strings that are not valid vtags are skipped.
func SurrogateKeys(vtags []string) []string {
	keys := make([]string, 0, len(vtags))
	for _, t := range vtags {
		if v, err := ParseVtag(t); err == nil {
			keys = append(keys, v.Entity+":"+v.ID)
		}
	}
	return sortedUnique(keys)
}

// SurrogateKeyHeader is the Surrogate-Key value: keys space-separated.
func SurrogateKeyHeader(vtags []string) string { return strings.Join(SurrogateKeys(vtags), " ") }

// CacheTagHeader is the Cache-Tag value: keys comma-separated, no spaces.
func CacheTagHeader(vtags []string) string { return strings.Join(SurrogateKeys(vtags), ",") }
