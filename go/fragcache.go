// fragcache.go — agent-context
// purpose: §1-6 (contract 0.4) fragment-aware caching flow: Fetch, Invalidate,
//
//	Revalidate over a pluggable Store; the library never owns keys or bytes
//
// owns: Tag, Fragment, CacheLookup, Store, Invalidator, Purger, Codec, Policy,
//
//	Versioned, Cache, CacheScope, CacheMiddleware, CacheScopeFrom, Fetch,
//	Invalidate, Revalidate, WithoutCache, ErrNoCacheScope
//
// works-with:
//   - cache.go — CacheEntry, CacheDiagnostics, SurrogateKeys (0.3, reused)
//   - render.go — reads the scope to fill meta.cache, Surrogate-Key and Vary
//   - memorystore.go — the built-in Store
//
// invariants: stdlib-only, no init(); scope appends are mutex-guarded; Get/Put
//
//	errors fail open, compute errors always propagate and are never cached
//
// refreshed: 2026-12-17 api-core-0.4.0-go
package apicore

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// ErrNoCacheScope is returned by Invalidate when no CacheScope is installed.
var ErrNoCacheScope = errors.New("apicore: no_cache_scope")

// Tag is one dimension of a fragment, e.g. {user, 42}. It maps to the vtag
// user:42@v<n> and the surrogate key user:42.
type Tag struct {
	Entity string
	ID     string
}

// Key returns the unversioned surrogate key entity:id.
func (t Tag) Key() string { return t.Entity + ":" + t.ID }

// Fragment says what to cache. Stores canonicalise tag order themselves.
type Fragment struct {
	Name string
	Tags []Tag
	// TTL of the stored value; 0 means the store default.
	TTL time.Duration
	// Group selects a store in Cache.Stores; "" is the default store.
	Group string
}

// CacheLookup is what a Store returns on a hit (contract name "Lookup"; renamed
// because 0.3 already exports the func Lookup for the code catalog).
type CacheLookup struct {
	Value []byte
	Entry CacheEntry
}

// Store reads and writes encoded fragments.
type Store interface {
	Get(ctx context.Context, f Fragment) (CacheLookup, bool, error)
	Put(ctx context.Context, f Fragment, value []byte) (CacheEntry, error)
}

// Invalidator bumps tag versions.
type Invalidator interface {
	Invalidate(ctx context.Context, tags ...Tag) error
}

// Purger purges CDN surrogate keys (entity:id).
type Purger interface {
	Purge(ctx context.Context, surrogateKeys []string) error
}

// Codec encodes fragment values for a Store. The default is encoding/json.
type Codec interface {
	Encode(value any) ([]byte, error)
	Decode(data []byte, target any) error
}

// Policy gates the request-driven cache switches.
type Policy interface {
	AllowBypass(r *http.Request) bool
	AllowVtags(r *http.Request) bool
}

// Versioned is the optional Store capability that enables Revalidate.
type Versioned interface {
	Versions(ctx context.Context, f Fragment) ([]string, error)
}

type jsonCodec struct{}

func (jsonCodec) Encode(v any) ([]byte, error) { return json.Marshal(v) }
func (jsonCodec) Decode(b []byte, t any) error { return json.Unmarshal(b, t) }

// Cache bundles the cache configuration. The zero value is pass-through:
// no stores, so every Fetch computes and records nothing.
type Cache struct {
	// Stores maps a group name to its Store; "" is the default group.
	Stores      map[string]Store
	Invalidator Invalidator
	Purger      Purger
	Codec       Codec
	// Policy defaults to AllowBypass=true, AllowVtags=false.
	Policy Policy
	// Now is an optional clock for synthetic entries and aggregation.
	Now func() time.Time
}

func (c Cache) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c Cache) codec() Codec {
	if c.Codec != nil {
		return c.Codec
	}
	return jsonCodec{}
}

// CacheScope is the per-request cache state: configuration, the request,
// its diagnostics, the request id and the entries recorded so far. It is
// safe for concurrent use.
type CacheScope struct {
	cache     Cache
	req       *http.Request
	diag      Diagnostics
	requestID string

	mu       sync.Mutex
	disabled bool
	entries  []CacheEntry
}

// NewCacheScope builds a scope for r. Diagnostics honour the Cache's Policy.
func NewCacheScope(c Cache, r *http.Request) *CacheScope {
	allowBypass, allowVtags := true, false
	if c.Policy != nil {
		allowBypass, allowVtags = c.Policy.AllowBypass(r), c.Policy.AllowVtags(r)
	}
	s := &CacheScope{
		cache:     c,
		req:       r,
		diag:      CacheDiagnostics(r, WithAllowBypass(allowBypass), WithAllowVtags(allowVtags)),
		requestID: "unknown",
	}
	if r != nil {
		if id, ok := FromContext(r.Context()); ok && id.ID != "" {
			s.requestID = id.ID
		}
	}
	return s
}

// Diagnostics returns the request's cache diagnostics.
func (s *CacheScope) Diagnostics() Diagnostics { return s.diag }

// RequestID returns the request id recorded as origin_request_id.
func (s *CacheScope) RequestID() string { return s.requestID }

// Disable makes later Fetch calls compute and record nothing.
func (s *CacheScope) Disable() {
	s.mu.Lock()
	s.disabled = true
	s.mu.Unlock()
}

// Disabled reports whether Disable was called.
func (s *CacheScope) Disabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.disabled
}

// Entries returns a copy of the recorded entries, in recording order.
func (s *CacheScope) Entries() []CacheEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]CacheEntry(nil), s.entries...)
}

func (s *CacheScope) record(e CacheEntry) {
	s.mu.Lock()
	s.entries = append(s.entries, e)
	s.mu.Unlock()
}

// synthetic is the §4.1 synthetic bypass entry.
func (s *CacheScope) synthetic(group string) CacheEntry {
	layer := group
	if layer == "" {
		layer = "default"
	}
	return CacheEntry{
		Status:          CacheStatusBypass,
		Layer:           layer,
		StoredAt:        s.cache.now().UTC().Format(time.RFC3339),
		Invalidation:    []string{},
		OriginRequestID: s.requestID,
		Vtags:           []string{},
	}
}

type cacheScopeKey struct{}
type cacheDisabledKey struct{}

// CacheMiddleware installs a CacheScope in each request's context. Place it
// inside RequestIDMiddleware so the identity exists.
func CacheMiddleware(next http.Handler, c Cache) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), cacheScopeKey{}, NewCacheScope(c, r))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// WithCacheScope returns a context carrying s (for tests and custom wiring).
func WithCacheScope(ctx context.Context, s *CacheScope) context.Context {
	return context.WithValue(ctx, cacheScopeKey{}, s)
}

// CacheScopeFrom returns the request's CacheScope, if installed.
func CacheScopeFrom(ctx context.Context) (*CacheScope, bool) {
	s, ok := ctx.Value(cacheScopeKey{}).(*CacheScope)
	return s, ok && s != nil
}

// WithoutCache returns a context under which Fetch computes and records
// nothing (the parent context and the scope itself are unaffected; use
// CacheScope.Disable to disable for the whole request).
func WithoutCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, cacheDisabledKey{}, true)
}

// Fetch implements the contract 0.4 section 4 algorithm: bypass, get,
// compute, put, record. compute errors propagate and are never cached;
// store errors fail open.
func Fetch[T any](ctx context.Context, f Fragment, compute func() (T, error)) (T, error) {
	s, ok := CacheScopeFrom(ctx)
	if !ok || s.Disabled() || ctx.Value(cacheDisabledKey{}) != nil {
		return compute()
	}
	store, ok := s.cache.Stores[f.Group]
	if !ok || store == nil {
		return compute()
	}
	codec := s.cache.codec()

	// put encodes and stores v, returning the store's entry.
	put := func(v T) (CacheEntry, bool) {
		b, err := codec.Encode(v)
		if err != nil {
			return CacheEntry{}, false
		}
		e, err := store.Put(ctx, f, b)
		if err != nil {
			return CacheEntry{}, false
		}
		return e, true
	}

	if s.diag.Bypass {
		v, err := compute()
		if err != nil {
			return v, err
		}
		if e, ok := put(v); ok {
			e.Status = CacheStatusBypass
			s.record(e)
		} else {
			s.record(s.synthetic(f.Group))
		}
		return v, nil
	}

	lk, found, err := store.Get(ctx, f)
	if err != nil {
		v, cerr := compute()
		if cerr != nil {
			return v, cerr
		}
		s.record(s.synthetic(f.Group))
		return v, nil
	}
	if found {
		var v T
		if codec.Decode(lk.Value, &v) == nil {
			s.record(lk.Entry)
			return v, nil
		}
	}
	v, err := compute()
	if err != nil {
		return v, err
	}
	if e, ok := put(v); ok {
		s.record(e)
	} else {
		s.record(s.synthetic(f.Group))
	}
	return v, nil
}

// Invalidate bumps the tags through the Invalidator, then purges their
// surrogate keys (unique, sorted entity:id) through the Purger. An
// Invalidator error skips the purge; a Purger error is returned after the
// bump. It returns ErrNoCacheScope when no scope is installed.
func Invalidate(ctx context.Context, tags ...Tag) error {
	s, ok := CacheScopeFrom(ctx)
	if !ok {
		return ErrNoCacheScope
	}
	if s.cache.Invalidator != nil {
		if err := s.cache.Invalidator.Invalidate(ctx, tags...); err != nil {
			return err
		}
	}
	if s.cache.Purger != nil {
		keys := make([]string, 0, len(tags))
		for _, t := range tags {
			keys = append(keys, t.Key())
		}
		return s.cache.Purger.Purge(ctx, sortedUnique(keys))
	}
	return nil
}

// RevalidateETag is the weak ETag for a set of vtags: W/"<md5 hex>" of the
// vtags sorted ascending, unique, joined with "\n".
func RevalidateETag(vtags []string) string {
	sum := md5.Sum([]byte(strings.Join(sortedUnique(vtags), "\n")))
	return `W/"` + hex.EncodeToString(sum[:]) + `"`
}

// Revalidate derives a weak ETag from the fragments' current vtags and
// reports whether r's If-None-Match matches it. It returns ("", false, nil)
// when no scope is installed or any fragment's store is not Versioned.
// Nothing is recorded; the handler answers 304 (WriteNotModified) or runs
// Fetch and sends the etag on the 200.
func Revalidate(ctx context.Context, r *http.Request, fragments ...Fragment) (string, bool, error) {
	s, ok := CacheScopeFrom(ctx)
	if !ok {
		return "", false, nil
	}
	var vtags []string
	for _, f := range fragments {
		v, ok := s.cache.Stores[f.Group].(Versioned)
		if !ok {
			return "", false, nil
		}
		vs, err := v.Versions(ctx, f)
		if err != nil {
			return "", false, err
		}
		vtags = append(vtags, vs...)
	}
	etag := RevalidateETag(vtags)
	matched := r != nil && ETagMatches(r.Header.Get("If-None-Match"), etag)
	return etag, matched, nil
}

// vtagsOf returns the sorted unique vtags of entries.
func vtagsOf(entries []CacheEntry) []string {
	var all []string
	for _, e := range entries {
		all = append(all, e.Vtags...)
	}
	sort.Strings(all)
	return sortedUnique(all)
}
