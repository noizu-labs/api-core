// store.go — agent-context
// purpose: optional Fragmented Keys (FK/1, fragmented-keys-go v0.1.0) adapter
//
//	implementing the api-core 0.4 Store, Invalidator and Versioned interfaces
//
// owns: Store, New, Option, ReadOnly, NoSidecar, Now, Prefix
// works-with:
//   - ../fragcache.go — the interfaces implemented here
//   - fragmented-keys-go fragkeys — key derivation, tag versions, handlers
//
// invariants: public FK API only; tags are sorted by (entity, id) and deduped
//
//	before the key is built; tags are built fresh per call (FK caches a tag's
//	version on the tag); Get/Put/Invalidate never panic on handler errors
//
// refreshed: 2026-12-17 go/fragkeys-v0.1.0
package fkstore

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"github.com/noizu-labs-fragmented-keys/fragmented-keys-go/fragkeys"
	apicore "github.com/noizu-labs/api-core/go"
)

// metaSuffix is appended to the payload key to name the sidecar entry.
const metaSuffix = ":meta"

// sidecar is the JSON stored next to a payload so a hit can report
// stored_at, origin_request_id and ttl_s. Payloads written by another
// service have none; Get then synthesises the fields.
type sidecar struct {
	StoredAt        string `json:"stored_at"`
	OriginRequestID string `json:"origin_request_id"`
	TTLS            *int   `json:"ttl_s"`
}

type config struct {
	readOnly  bool
	noSidecar bool
	now       func() time.Time
	prefix    *string
}

// Option configures New.
type Option func(*config)

// ReadOnly makes Put a no-op (it still returns a miss entry). Use it for a
// cache owned by another service that this API only reads.
func ReadOnly() Option { return func(c *config) { c.readOnly = true } }

// NoSidecar neither writes nor reads the ":meta" sidecar entry. Hits report
// stored_at now, origin "unknown" and a null ttl.
func NoSidecar() Option { return func(c *config) { c.noSidecar = true } }

// Now sets the clock used for stored_at and expires_at.
func Now(f func() time.Time) Option { return func(c *config) { c.now = f } }

// Prefix sets the FK tag prefix (fragkeys.WithPrefix) for every tag built.
// It must match the writer's prefix when sharing a cache.
func Prefix(p string) Option { return func(c *config) { c.prefix = &p } }

// Store adapts a fragkeys.CacheHandler to apicore.Store, apicore.Invalidator
// and apicore.Versioned. It is safe for concurrent use as far as the
// handler is.
//
// FK/1 caveat: Invalidate is a read-then-write of the tag version, so two
// concurrent invalidations of one tag can both read v and both write v+0.1.
// The result is still a changed version (the cache is correctly invalidated);
// only the count of bumps is lost. FK/2 makes the bump atomic.
type Store struct {
	h fragkeys.CacheHandler
	c config
}

var (
	_ apicore.Store       = (*Store)(nil)
	_ apicore.Invalidator = (*Store)(nil)
	_ apicore.Versioned   = (*Store)(nil)
)

// New returns a Store over h.
func New(h fragkeys.CacheHandler, opts ...Option) *Store {
	s := &Store{h: h}
	for _, o := range opts {
		o(&s.c)
	}
	return s
}

func (s *Store) now() time.Time {
	if s.c.now != nil {
		return s.c.now()
	}
	return time.Now()
}

// canonical sorts tags by (entity, id) and drops duplicates, so the key never
// depends on caller order (FK/1 keys are insertion-order sensitive).
func canonical(tags []apicore.Tag) []apicore.Tag {
	out := append([]apicore.Tag(nil), tags...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Entity != out[j].Entity {
			return out[i].Entity < out[j].Entity
		}
		return out[i].ID < out[j].ID
	})
	uniq := out[:0]
	for i, t := range out {
		if i == 0 || t != out[i-1] {
			uniq = append(uniq, t)
		}
	}
	return uniq
}

// fkTags builds fresh standard tags; FK caches a tag's version on the tag, so
// reusing tags across calls would hide an invalidation.
func (s *Store) fkTags(tags []apicore.Tag) []fragkeys.Tag {
	out := make([]fragkeys.Tag, 0, len(tags))
	for _, t := range canonical(tags) {
		opts := []fragkeys.TagOption{fragkeys.WithHandler(s.h)}
		if s.c.prefix != nil {
			opts = append(opts, fragkeys.WithPrefix(*s.c.prefix))
		}
		out = append(out, fragkeys.NewStandardTag(t.Entity, t.ID, opts...))
	}
	return out
}

func (s *Store) key(f apicore.Fragment) *fragkeys.Key {
	k := fragkeys.NewKey(f.Name, s.fkTags(f.Tags)...)
	if f.Group != "" {
		k = k.WithGroupID(f.Group)
	}
	return k
}

// resolve returns the hashed key and the vtags at the current versions. The
// vtags are read first (seeding absent tags), then the key is resolved with
// one bulk fetch; a concurrent Invalidate between the two can pair a new key
// with old vtags, which costs at worst one stale-labelled response.
func (s *Store) resolve(ctx context.Context, f apicore.Fragment) (string, []string, error) {
	k := s.key(f)
	vtags, err := k.Vtags(ctx)
	if err != nil {
		return "", nil, err
	}
	ks, err := k.String(ctx)
	if err != nil {
		return "", nil, err
	}
	return ks, vtags, nil
}

func (s *Store) entry(f apicore.Fragment, status string, vtags []string, storedAt time.Time, origin string, ttl *int) apicore.CacheEntry {
	inval := []string{}
	if ttl != nil && *ttl > 0 {
		inval = append(inval, "ttl")
	}
	if len(f.Tags) > 0 {
		inval = append(inval, "vtag")
	}
	if vtags == nil {
		vtags = []string{}
	}
	e := apicore.CacheEntry{
		Status:          status,
		Layer:           s.h.GroupName(),
		StoredAt:        storedAt.UTC().Format(time.RFC3339),
		Invalidation:    inval,
		OriginRequestID: origin,
		Vtags:           vtags,
		TTLS:            ttl,
	}
	if ttl != nil && *ttl > 0 {
		ex := storedAt.Add(time.Duration(*ttl) * time.Second).UTC().Format(time.RFC3339)
		e.ExpiresAt = &ex
	}
	return e
}

// Get returns the fragment at its current tag versions. One GetMulti reads
// the payload and its sidecar.
func (s *Store) Get(ctx context.Context, f apicore.Fragment) (apicore.CacheLookup, bool, error) {
	key, vtags, err := s.resolve(ctx, f)
	if err != nil {
		return apicore.CacheLookup{}, false, err
	}
	keys := []string{key}
	if !s.c.noSidecar {
		keys = append(keys, key+metaSuffix)
	}
	vals, err := s.h.GetMulti(ctx, keys)
	if err != nil {
		return apicore.CacheLookup{}, false, err
	}
	payload, ok := vals[key]
	if !ok {
		return apicore.CacheLookup{}, false, nil
	}
	storedAt, origin, ttl := s.now(), "unknown", (*int)(nil)
	if raw, ok := vals[key+metaSuffix]; ok {
		var m sidecar
		if json.Unmarshal([]byte(raw), &m) == nil {
			if t, err := time.Parse(time.RFC3339, m.StoredAt); err == nil {
				storedAt = t
			}
			if m.OriginRequestID != "" {
				origin = m.OriginRequestID
			}
			ttl = m.TTLS
		}
	}
	return apicore.CacheLookup{
		Value: []byte(payload),
		Entry: s.entry(f, apicore.CacheStatusHit, vtags, storedAt, origin, ttl),
	}, true, nil
}

// Put writes the payload, then the sidecar, with the fragment TTL, and
// returns the miss entry. With ReadOnly it writes nothing.
func (s *Store) Put(ctx context.Context, f apicore.Fragment, value []byte) (apicore.CacheEntry, error) {
	key, vtags, err := s.resolve(ctx, f)
	if err != nil {
		return apicore.CacheEntry{}, err
	}
	now := s.now()
	origin := "unknown"
	if id, ok := apicore.FromContext(ctx); ok && id.ID != "" {
		origin = id.ID
	}
	var ttl *int
	if f.TTL > 0 {
		secs := int(f.TTL / time.Second)
		ttl = &secs
	}
	if !s.c.readOnly {
		if err := s.h.Set(ctx, key, string(value), f.TTL); err != nil {
			return apicore.CacheEntry{}, err
		}
		if !s.c.noSidecar {
			meta, err := json.Marshal(sidecar{StoredAt: now.UTC().Format(time.RFC3339), OriginRequestID: origin, TTLS: ttl})
			if err != nil {
				return apicore.CacheEntry{}, err
			}
			if err := s.h.Set(ctx, key+metaSuffix, string(meta), f.TTL); err != nil {
				return apicore.CacheEntry{}, err
			}
		}
	}
	return s.entry(f, apicore.CacheStatusMiss, vtags, now, origin, ttl), nil
}

// Invalidate increments each tag's FK version (read-then-write in FK/1; see
// the Store doc). Old entries become unreachable and expire by their TTL.
func (s *Store) Invalidate(ctx context.Context, tags ...apicore.Tag) error {
	for _, t := range s.fkTags(tags) {
		if err := t.Increment(ctx); err != nil {
			return err
		}
	}
	return nil
}

// Versions returns the fragment's current vtags without reading the payload.
func (s *Store) Versions(ctx context.Context, f apicore.Fragment) ([]string, error) {
	return s.key(f).Vtags(ctx)
}
