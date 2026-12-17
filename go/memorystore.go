// memorystore.go — agent-context
// purpose: §8 (contract 0.4) in-process Store + Invalidator + Versioned for
//
//	tests, demos and single-process apps; not Fragmented Keys
//
// owns: MemoryStore, MemoryStoreOptions, NewMemoryStore
// works-with:
//   - fragcache.go — the Store/Invalidator/Versioned interfaces it implements
//
// invariants: one mutex guards versions and entries; tag versions start at 1
//
//	and Invalidate adds 1; expired entries are misses; injectable clock
//
// refreshed: 2026-12-17 api-core-0.4.0-go
package apicore

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MemoryStoreOptions configures NewMemoryStore. The zero value is valid.
type MemoryStoreOptions struct {
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// DefaultTTL applies when a Fragment's TTL is 0; 0 means no expiry.
	DefaultTTL time.Duration
}

type memEntry struct {
	value     []byte
	storedAt  time.Time
	expiresAt *time.Time
	ttl       time.Duration
	origin    string
}

// MemoryStore keeps fragments in memory. It implements Store, Invalidator
// and Versioned and is safe for concurrent use.
type MemoryStore struct {
	opts     MemoryStoreOptions
	mu       sync.Mutex
	versions map[string]int
	entries  map[string]memEntry
}

// NewMemoryStore returns an empty MemoryStore.
func NewMemoryStore(opts MemoryStoreOptions) *MemoryStore {
	return &MemoryStore{opts: opts, versions: map[string]int{}, entries: map[string]memEntry{}}
}

func (m *MemoryStore) now() time.Time {
	if m.opts.Now != nil {
		return m.opts.Now()
	}
	return time.Now()
}

// vtagsLocked returns the sorted unique vtags of f; the caller holds m.mu.
func (m *MemoryStore) vtagsLocked(f Fragment) []string {
	keys := make([]string, 0, len(f.Tags))
	for _, t := range f.Tags {
		keys = append(keys, t.Key())
	}
	keys = sortedUnique(keys)
	out := make([]string, len(keys))
	for i, k := range keys {
		v := m.versions[k]
		if v == 0 {
			v = 1
		}
		out[i] = k + "@v" + strconv.Itoa(v)
	}
	sort.Strings(out)
	return out
}

func (m *MemoryStore) entryFor(f Fragment, status string, e memEntry, vtags []string) CacheEntry {
	inval := []string{}
	if e.ttl > 0 {
		inval = append(inval, "ttl")
	}
	if len(f.Tags) > 0 {
		inval = append(inval, "vtag")
	}
	ce := CacheEntry{
		Status:          status,
		Layer:           "memory",
		StoredAt:        e.storedAt.UTC().Format(time.RFC3339),
		Invalidation:    inval,
		OriginRequestID: e.origin,
		Vtags:           vtags,
	}
	if e.expiresAt != nil {
		s := e.expiresAt.UTC().Format(time.RFC3339)
		ce.ExpiresAt = &s
		secs := int(e.ttl / time.Second)
		ce.TTLS = &secs
	}
	return ce
}

// Get returns the fragment at its current tag versions, or a miss.
func (m *MemoryStore) Get(_ context.Context, f Fragment) (CacheLookup, bool, error) {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	vtags := m.vtagsLocked(f)
	key := memKey(f.Name, vtags)
	e, ok := m.entries[key]
	if !ok {
		return CacheLookup{}, false, nil
	}
	if e.expiresAt != nil && !now.Before(*e.expiresAt) {
		delete(m.entries, key)
		return CacheLookup{}, false, nil
	}
	return CacheLookup{Value: append([]byte(nil), e.value...), Entry: m.entryFor(f, CacheStatusHit, e, vtags)}, true, nil
}

// Put stores value under the fragment's current tag versions.
func (m *MemoryStore) Put(ctx context.Context, f Fragment, value []byte) (CacheEntry, error) {
	now := m.now()
	origin := "unknown"
	if s, ok := CacheScopeFrom(ctx); ok {
		origin = s.RequestID()
	}
	ttl := f.TTL
	if ttl == 0 {
		ttl = m.opts.DefaultTTL
	}
	e := memEntry{value: append([]byte(nil), value...), storedAt: now, ttl: ttl, origin: origin}
	if ttl > 0 {
		ex := now.Add(ttl)
		e.expiresAt = &ex
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	vtags := m.vtagsLocked(f)
	m.entries[memKey(f.Name, vtags)] = e
	return m.entryFor(f, CacheStatusMiss, e, vtags), nil
}

// Invalidate adds 1 to each tag's version; older entries become unreachable.
func (m *MemoryStore) Invalidate(_ context.Context, tags ...Tag) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range sortedUniqueKeys(tags) {
		v := m.versions[k]
		if v == 0 {
			v = 1
		}
		m.versions[k] = v + 1
	}
	return nil
}

// Versions returns the fragment's current vtags (sorted, unique).
func (m *MemoryStore) Versions(_ context.Context, f Fragment) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.vtagsLocked(f), nil
}

func sortedUniqueKeys(tags []Tag) []string {
	keys := make([]string, 0, len(tags))
	for _, t := range tags {
		keys = append(keys, t.Key())
	}
	return sortedUnique(keys)
}

func memKey(name string, vtags []string) string { return name + "|" + strings.Join(vtags, ",") }
