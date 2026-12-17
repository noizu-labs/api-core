// store.go — agent-context
// purpose: optional Fragmented Keys (FK/2, fragmented-keys-go v0.2.0) adapter
//
//	implementing the api-core 0.4 Store, Invalidator and Versioned interfaces
//
// owns: Store, New, Option, ReadOnly, NoSidecar, Now, Prefix, Config, IncrementTTL
// works-with:
//   - ../fragcache.go — the interfaces implemented here
//   - fragmented-keys-go fk2 — canonical keys, vtags, atomic increment, sidecar
//
// invariants: public FK/2 API only; tag order/dedupe is FK/2's (no adapter
//
//	sorting); one Resolve per Get/Put gives digest and vtags together (no
//	read race between them); sidecar bytes come from fk2.MarshalMeta;
//	Get/Put/Invalidate never panic on handler errors
//
// refreshed: 2026-12-17 go/fragkeys-v0.2.0
package fkstore

import (
	"context"
	"fmt"
	"time"

	"github.com/noizu-labs-fragmented-keys/fragmented-keys-go/fk2"
	apicore "github.com/noizu-labs/api-core/go"
)

type config struct {
	readOnly  bool
	noSidecar bool
	now       func() time.Time
	prefix    *string
	cfg       *fk2.Config
	incrTTL   []fk2.WriteOption
}

// Option configures New.
type Option func(*config)

// ReadOnly makes Put write nothing: no payload and no sidecar (it still
// returns a miss entry). Use it for a cache owned by another service that
// this API only reads. Resolving a key may still seed a missing tag version
// with SET NX, as every FK/2 read does (spec 13.3); concurrent seeders
// converge on one value, so this never changes the owner's keys.
func ReadOnly() Option { return func(c *config) { c.readOnly = true } }

// NoSidecar neither writes nor reads the ":meta" sidecar entry. Hits report
// stored_at now, origin "unknown" and a null ttl.
func NoSidecar() Option { return func(c *config) { c.noSidecar = true } }

// Now sets the clock used for stored_at and expires_at (and, when the adapter
// owns its FK/2 config, for version seeds).
func Now(f func() time.Time) Option { return func(c *config) { c.now = f } }

// Prefix sets the FK/2 tag prefix for every tag built. It must match the
// writer's prefix when sharing a cache. The implicit epoch tag takes its
// prefix from the FK/2 config: the adapter sets it only on a config it owns;
// with Config(...) set the prefix on that config yourself.
func Prefix(p string) Option { return func(c *config) { c.prefix = &p } }

// Config supplies the FK/2 config (TTL policy, epoch, clock). Without it the
// adapter owns a fresh fk2.NewConfig(), isolated from fk2.Default.
func Config(cfg *fk2.Config) Option { return func(c *config) { c.cfg = cfg } }

// IncrementTTL overrides the version-key TTL on Invalidate (fk2.OverrideTTL):
// fk2.TTLSeconds(n) to set one, fk2.NoTTL to remove it. Without it the FK/2
// TTL policy decides.
func IncrementTTL(t fk2.TTL) Option {
	return func(c *config) { c.incrTTL = []fk2.WriteOption{fk2.OverrideTTL(t)} }
}

// Store adapts an fk2.Handler to apicore.Store, apicore.Invalidator and
// apicore.Versioned. It is safe for concurrent use as far as the handler is.
// Invalidate is FK/2's atomic increment, so N concurrent invalidations of one
// tag advance its version by exactly N.
type Store struct {
	h   fk2.Handler
	cfg *fk2.Config
	c   config
}

var (
	_ apicore.Store       = (*Store)(nil)
	_ apicore.Invalidator = (*Store)(nil)
	_ apicore.Versioned   = (*Store)(nil)
)

// New returns a Store over h (fk2.NewMemoryHandler or fk2redis.New).
func New(h fk2.Handler, opts ...Option) *Store {
	s := &Store{h: h}
	for _, o := range opts {
		o(&s.c)
	}
	s.cfg = s.c.cfg
	if s.cfg == nil {
		s.cfg = fk2.NewConfig()
		if s.c.prefix != nil {
			s.cfg.SetPrefix(*s.c.prefix)
		}
		if s.c.now != nil {
			s.cfg.SetClock(s.c.now)
		}
	}
	return s
}

func (s *Store) now() time.Time {
	if s.c.now != nil {
		return s.c.now()
	}
	return s.cfg.Now()
}

// fkTags builds standard (entity, id) tags on this store's handler and
// config. FK/2 sorts and de-duplicates at resolution.
func (s *Store) fkTags(tags []apicore.Tag) ([]*fk2.Tag, error) {
	out := make([]*fk2.Tag, 0, len(tags))
	seen := make(map[apicore.Tag]bool, len(tags))
	for _, t := range tags {
		if seen[t] {
			continue // duplicate (entity, id): bump or render it once
		}
		seen[t] = true
		opts := []fk2.TagOption{fk2.WithHandler(s.h), fk2.WithConfig(s.cfg)}
		if s.c.prefix != nil {
			opts = append(opts, fk2.WithPrefix(*s.c.prefix))
		}
		ft, err := fk2.NewStandardTag(t.Entity, t.ID, opts...)
		if err != nil {
			return nil, err
		}
		out = append(out, ft)
	}
	return out, nil
}

func (s *Store) key(f apicore.Fragment) (*fk2.Key, error) {
	tags, err := s.fkTags(f.Tags)
	if err != nil {
		return nil, err
	}
	k := s.cfg.NewKey(f.Name, tags...)
	if f.Group != "" {
		k = k.WithGroup(f.Group)
	}
	return k, nil
}

// resolve derives digest and vtags from one FK/2 resolution (one GetMulti of
// the version keys), so they always describe the same key.
func (s *Store) resolve(ctx context.Context, f apicore.Fragment) (*fk2.Resolved, error) {
	k, err := s.key(f)
	if err != nil {
		return nil, err
	}
	return k.Resolve(ctx)
}

// entryVtags are the vtags reported in meta.cache and Surrogate-Key: the
// caller's own tags, without FK/2's implicit epoch tag (a process-wide bust
// handle, not a fragment tag). Versions keeps it, so an epoch bump still
// changes the ETag.
func entryVtags(r *fk2.Resolved) []string {
	out := make([]string, 0, len(r.Tags))
	for _, t := range r.Tags {
		if t.Tag.Name() == fk2.EpochTagName && t.Tag.Instance() == fk2.EpochTagInstance {
			continue
		}
		out = append(out, t.Tag.SurrogateKey()+"@v"+fk2.FormatVersion(t.Version))
	}
	return out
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

// Get returns the fragment at its current tag versions. Round trips: one
// GetMulti for the version keys (Resolve) and one GetMulti for the payload
// and its spec-16 sidecar.
func (s *Store) Get(ctx context.Context, f apicore.Fragment) (apicore.CacheLookup, bool, error) {
	r, err := s.resolve(ctx, f)
	if err != nil {
		return apicore.CacheLookup{}, false, err
	}
	keys := []string{r.Digest}
	if !s.c.noSidecar {
		keys = append(keys, fk2.SidecarKey(r.Digest))
	}
	vals, err := s.h.GetMulti(ctx, keys)
	if err != nil {
		return apicore.CacheLookup{}, false, err
	}
	payload, ok := vals[r.Digest]
	if !ok {
		return apicore.CacheLookup{}, false, nil
	}
	storedAt, origin, ttl := s.now(), "unknown", (*int)(nil)
	if raw, ok := vals[fk2.SidecarKey(r.Digest)]; ok {
		if m := fk2.ParseMeta(raw); m != nil {
			if !m.StoredAt.IsZero() {
				storedAt = m.StoredAt
			}
			if m.OriginRequestID != "" {
				origin = m.OriginRequestID
			}
			if m.TTLSeconds != nil {
				n := int(*m.TTLSeconds)
				ttl = &n
			}
		}
	}
	return apicore.CacheLookup{
		Value: []byte(payload),
		Entry: s.entry(f, apicore.CacheStatusHit, entryVtags(r), storedAt, origin, ttl),
	}, true, nil
}

// Put writes the payload and its spec-16 sidecar in one SetMulti with the
// fragment TTL, and returns the miss entry. With ReadOnly it writes nothing.
func (s *Store) Put(ctx context.Context, f apicore.Fragment, value []byte) (apicore.CacheEntry, error) {
	r, err := s.resolve(ctx, f)
	if err != nil {
		return apicore.CacheEntry{}, err
	}
	now := s.now()
	origin := "unknown"
	if id, ok := apicore.FromContext(ctx); ok && id.ID != "" {
		origin = id.ID
	}
	var ttl *int
	fkttl := fk2.NoTTL // fragment TTL 0: no expiry
	if f.TTL > 0 {
		secs := int(f.TTL / time.Second)
		ttl = &secs
		fkttl = fk2.TTLDuration(f.TTL)
	}
	if !s.c.readOnly {
		entries := []fk2.Entry{{Key: r.Digest, Value: string(value), TTL: fkttl}}
		if !s.c.noSidecar {
			m := fk2.Meta{StoredAt: now, OriginRequestID: origin}
			if ttl != nil {
				n := int64(*ttl)
				m.TTLSeconds = &n
			}
			entries = append(entries, fk2.Entry{Key: fk2.SidecarKey(r.Digest), Value: fk2.MarshalMeta(m), TTL: fkttl})
		}
		if err := s.h.SetMulti(ctx, entries); err != nil {
			return apicore.CacheEntry{}, err
		}
	}
	return s.entry(f, apicore.CacheStatusMiss, entryVtags(r), now, origin, ttl), nil
}

// Invalidate atomically increments each tag's FK/2 version (spec 13.4). Old
// entries become unreachable and expire by their TTL. IncrementTTL overrides
// the version-key TTL.
func (s *Store) Invalidate(ctx context.Context, tags ...apicore.Tag) error {
	fts, err := s.fkTags(tags)
	if err != nil {
		return err
	}
	for i, t := range fts {
		if _, err := t.Increment(ctx, s.c.incrTTL...); err != nil {
			return fmt.Errorf("fkstore: invalidated %d of %d tags before failing: %w", i, len(fts), err)
		}
	}
	return nil
}

// Versions returns the fragment's current vtags (FK/2 vtags, including the
// implicit epoch tag) without reading the payload.
func (s *Store) Versions(ctx context.Context, f apicore.Fragment) ([]string, error) {
	r, err := s.resolve(ctx, f)
	if err != nil {
		return nil, err
	}
	return r.Vtags(), nil
}
