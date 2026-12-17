package fkstore

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noizu-labs-fragmented-keys/fragmented-keys-go/fk2"
	"github.com/noizu-labs-fragmented-keys/fragmented-keys-go/fk2redis"
	apicore "github.com/noizu-labs/api-core/go"
	"github.com/redis/go-redis/v9"
)

func frag(tags ...apicore.Tag) apicore.Fragment {
	return apicore.Fragment{Name: "user", Tags: tags, TTL: time.Minute}
}

var user42 = apicore.Tag{Entity: "user", ID: "42"}

func TestMissHitInvalidateMiss(t *testing.T) {
	ctx := context.Background()
	s := New(fk2.NewMemoryHandler("memory"))
	f := frag(user42)
	if _, ok, err := s.Get(ctx, f); ok || err != nil {
		t.Fatalf("cold Get = %v, %v; want miss", ok, err)
	}
	e, err := s.Put(ctx, f, []byte(`{"a":1}`))
	if err != nil || e.Status != apicore.CacheStatusMiss {
		t.Fatalf("Put = %+v, %v", e, err)
	}
	lk, ok, err := s.Get(ctx, f)
	if !ok || err != nil || string(lk.Value) != `{"a":1}` || lk.Entry.Status != apicore.CacheStatusHit {
		t.Fatalf("warm Get = %+v, %v, %v", lk, ok, err)
	}
	if err := s.Invalidate(ctx, user42); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Get(ctx, f); ok {
		t.Fatal("Get after Invalidate should miss")
	}
}

var vtagRE = regexp.MustCompile(`^user:42@v\d+$`)

func TestVtagsChangeAfterInvalidate(t *testing.T) {
	ctx := context.Background()
	s := New(fk2.NewMemoryHandler("memory"))
	f := frag(user42)
	before, err := userVtags(s, f)
	if err != nil || len(before) != 1 || !vtagRE.MatchString(before[0]) {
		t.Fatalf("Versions = %v, %v", before, err)
	}
	again, _ := userVtags(s, f)
	if again[0] != before[0] {
		t.Fatalf("Versions unstable: %v vs %v", before, again)
	}
	if err := s.Invalidate(ctx, user42); err != nil {
		t.Fatal(err)
	}
	after, _ := userVtags(s, f)
	if after[0] == before[0] || !vtagRE.MatchString(after[0]) {
		t.Fatalf("vtag did not change: %v -> %v", before, after)
	}
}

func TestSidecarFields(t *testing.T) {
	h := fk2.NewMemoryHandler("memory")
	clock := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	s := New(h, Now(func() time.Time { return clock }))
	f := frag(user42)

	// Origin comes from the request identity in the context.
	var origin string
	rec := httptest.NewRecorder()
	apicore.RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, _ := apicore.FromContext(r.Context())
		origin = id.ID
		if _, err := s.Put(r.Context(), f, []byte(`"v"`)); err != nil {
			t.Error(err)
		}
	})).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if origin == "" {
		t.Fatal("no request id")
	}

	r, _ := s.resolve(context.Background(), f)
	raw, ok, _ := h.Get(context.Background(), fk2.SidecarKey(r.Digest))
	if raw != fk2.MarshalMeta(fk2.Meta{StoredAt: time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC), OriginRequestID: origin, TTLSeconds: ptr(int64(60))}) {
		t.Fatalf("sidecar not in spec 16.2 format: %s", raw)
	}
	if !ok {
		t.Fatal("sidecar not written")
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	if m["stored_at"] != "2026-12-17T12:00:00Z" || m["origin_request_id"] != origin || m["ttl_s"] != float64(60) {
		t.Fatalf("sidecar = %v", m)
	}

	clock = clock.Add(30 * time.Second) // a later reader's clock must not move stored_at
	lk, ok, _ := s.Get(context.Background(), f)
	e := lk.Entry
	if !ok || e.StoredAt != "2026-12-17T12:00:00Z" || e.OriginRequestID != origin || e.Layer != "memory" ||
		e.TTLS == nil || *e.TTLS != 60 || e.ExpiresAt == nil || *e.ExpiresAt != "2026-12-17T12:01:00Z" ||
		strings.Join(e.Invalidation, ",") != "ttl,vtag" || len(e.Vtags) != 1 || !vtagRE.MatchString(e.Vtags[0]) {
		t.Fatalf("entry = %+v", e)
	}
}

func TestMissingSidecarFromOtherService(t *testing.T) {
	ctx := context.Background()
	h := fk2.NewMemoryHandler("memory")
	clock := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	s := New(h, Now(func() time.Time { return clock }))
	f := frag(user42)
	r, err := s.resolve(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Set(ctx, r.Digest, `{"planted":true}`, fk2.TTLSeconds(60)); err != nil { // "another service" wrote it
		t.Fatal(err)
	}
	lk, ok, _ := s.Get(ctx, f)
	e := lk.Entry
	if !ok || string(lk.Value) != `{"planted":true}` || e.OriginRequestID != "unknown" || e.StoredAt != "2026-12-17T09:00:00Z" ||
		e.TTLS != nil || e.ExpiresAt != nil || strings.Join(e.Invalidation, ",") != "vtag" {
		t.Fatalf("lookup = %+v ok=%v", lk, ok)
	}
}

func TestReadOnlyWritesNothing(t *testing.T) {
	ctx := context.Background()
	h := fk2.NewMemoryHandler("memory")
	s := New(h, ReadOnly())
	f := frag(user42)
	e, err := s.Put(ctx, f, []byte(`"x"`))
	if err != nil || e.Status != apicore.CacheStatusMiss || e.OriginRequestID != "unknown" {
		t.Fatalf("Put = %+v, %v", e, err)
	}
	r, _ := s.resolve(ctx, f)
	if _, ok, _ := h.Get(ctx, r.Digest); ok {
		t.Fatal("ReadOnly wrote the payload")
	}
	if _, ok, _ := h.Get(ctx, fk2.SidecarKey(r.Digest)); ok {
		t.Fatal("ReadOnly wrote the sidecar")
	}
	if _, ok, _ := s.Get(ctx, f); ok {
		t.Fatal("Get should miss")
	}
}

func TestNoSidecar(t *testing.T) {
	ctx := context.Background()
	h := fk2.NewMemoryHandler("memory")
	s := New(h, NoSidecar())
	f := frag(user42)
	if _, err := s.Put(ctx, f, []byte(`1`)); err != nil {
		t.Fatal(err)
	}
	r, _ := s.resolve(ctx, f)
	if _, ok, _ := h.Get(ctx, fk2.SidecarKey(r.Digest)); ok {
		t.Fatal("NoSidecar wrote a sidecar")
	}
	lk, ok, _ := s.Get(ctx, f)
	if !ok || lk.Entry.OriginRequestID != "unknown" || lk.Entry.TTLS != nil {
		t.Fatalf("lookup = %+v", lk)
	}
}

func TestTagOrderIndependence(t *testing.T) {
	ctx := context.Background()
	s := New(fk2.NewMemoryHandler("memory"))
	a := frag(apicore.Tag{Entity: "org", ID: "7"}, user42)
	b := frag(user42, apicore.Tag{Entity: "org", ID: "7"}, user42) // reordered and duplicated
	ra, _ := s.resolve(ctx, a)
	rb, _ := s.resolve(ctx, b)
	if ra.Digest != rb.Digest {
		t.Fatalf("keys differ: %s vs %s", ra.Digest, rb.Digest)
	}
	if _, err := s.Put(ctx, a, []byte(`"v"`)); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Get(ctx, b); !ok {
		t.Fatal("reordered fragment missed")
	}
	va, _ := s.Versions(ctx, a)
	vb, _ := s.Versions(ctx, b)
	if strings.Join(va, ",") != strings.Join(vb, ",") || len(va) != 3 { // epoch + org + user
		t.Fatalf("vtags %v vs %v", va, vb)
	}
}

func TestPrefixAndGroupChangeKey(t *testing.T) {
	ctx := context.Background()
	h := fk2.NewMemoryHandler("memory")
	f := frag(user42)
	r1, _ := New(h).resolve(ctx, f)
	r2, _ := New(h, Prefix("XX")).resolve(ctx, f)
	g := f
	g.Group = "tenant7"
	r3, _ := New(h).resolve(ctx, g)
	k1, k2, k3 := r1.Digest, r2.Digest, r3.Digest
	if k1 == k2 || k1 == k3 {
		t.Fatalf("expected distinct keys, got %s %s %s", k1, k2, k3)
	}
}

func TestRevalidateEtag(t *testing.T) {
	ctx := context.Background()
	s := New(fk2.NewMemoryHandler("memory"))
	c := apicore.Cache{Stores: map[string]apicore.Store{"": s}, Invalidator: s}
	r := httptest.NewRequest("GET", "/", nil)
	ctx = apicore.WithCacheScope(ctx, apicore.NewCacheScope(c, r))
	f := frag(user42)

	e1, matched, err := apicore.Revalidate(ctx, r, f)
	if err != nil || matched || e1 == "" {
		t.Fatalf("Revalidate = %q %v %v", e1, matched, err)
	}
	r.Header.Set("If-None-Match", e1)
	e2, matched, _ := apicore.Revalidate(ctx, r, f)
	if e2 != e1 || !matched {
		t.Fatalf("etag unstable or unmatched: %q %q %v", e1, e2, matched)
	}
	if err := apicore.Invalidate(ctx, user42); err != nil {
		t.Fatal(err)
	}
	e3, matched, _ := apicore.Revalidate(ctx, r, f)
	if e3 == e1 || matched {
		t.Fatalf("etag did not change after Invalidate: %q %q %v", e1, e3, matched)
	}
}

func TestEndToEndMiddlewareFetchRespond(t *testing.T) {
	s := New(fk2.NewMemoryHandler("memory"))
	c := apicore.Cache{Stores: map[string]apicore.Store{"": s}, Invalidator: s}
	computed := 0
	h := apicore.RequestIDMiddleware(apicore.CacheMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, err := apicore.Fetch(r.Context(), frag(user42), func() (map[string]any, error) {
			computed++
			return map[string]any{"kind": "user", "ref": "ref.user.42", "version": "1", "id": "42"}, nil
		})
		if err != nil {
			t.Error(err)
		}
		env, err := apicore.One(v, apicore.WithMeta(apicore.MetaFromRequest(r, "2026-12-01")))
		if err != nil {
			t.Error(err)
		}
		if err := apicore.Respond(w, r, &env); err != nil {
			t.Error(err)
		}
	}), c))

	get := func() (string, string, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/users/42", nil))
		var body struct {
			Meta struct {
				Cache struct {
					Status string `json:"status"`
					Layer  string `json:"layer"`
				} `json:"cache"`
			} `json:"meta"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Meta.Cache.Status, body.Meta.Cache.Layer, rec.Header().Get("Surrogate-Key")
	}
	if st, layer, sk := get(); st != "miss" || layer != "memory" || sk != "user:42" {
		t.Fatalf("first: %s %s %q", st, layer, sk)
	}
	if st, _, sk := get(); st != "hit" || sk != "user:42" {
		t.Fatalf("second: %s %q", st, sk)
	}
	if err := s.Invalidate(context.Background(), user42); err != nil {
		t.Fatal(err)
	}
	if st, _, _ := get(); st != "miss" {
		t.Fatalf("after invalidate: %s", st)
	}
	if computed != 2 {
		t.Fatalf("computed %d times, want 2", computed)
	}
}

func ptr[T any](v T) *T { return &v }

// userVtags returns the vtags of f without the implicit epoch tag.
func userVtags(s *Store, f apicore.Fragment) ([]string, error) {
	v, err := s.Versions(context.Background(), f)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, x := range v {
		if !strings.HasPrefix(x, "epoch:") {
			out = append(out, x)
		}
	}
	return out, nil
}

// countingHandler counts handler calls to prove the round-trip budget.
type countingHandler struct {
	*fk2.MemoryHandler
	getMulti, setMulti, other int
}

func (c *countingHandler) GetMulti(ctx context.Context, k []string) (map[string]string, error) {
	c.getMulti++
	return c.MemoryHandler.GetMulti(ctx, k)
}
func (c *countingHandler) SetMulti(ctx context.Context, e []fk2.Entry) error {
	c.setMulti++
	return c.MemoryHandler.SetMulti(ctx, e)
}
func (c *countingHandler) Get(ctx context.Context, k string) (string, bool, error) {
	c.other++
	return c.MemoryHandler.Get(ctx, k)
}

func TestHitRoundTrips(t *testing.T) {
	ctx := context.Background()
	h := &countingHandler{MemoryHandler: fk2.NewMemoryHandler("memory")}
	s := New(h)
	f := frag(user42, apicore.Tag{Entity: "org", ID: "7"}, apicore.Tag{Entity: "team", ID: "3"})
	if _, err := s.Put(ctx, f, []byte(`"v"`)); err != nil { // seeds tags, writes
		t.Fatal(err)
	}
	h.getMulti, h.setMulti, h.other = 0, 0, 0
	if _, ok, _ := s.Get(ctx, f); !ok {
		t.Fatal("expected hit")
	}
	if h.getMulti != 2 || h.setMulti != 0 || h.other != 0 {
		t.Fatalf("hit cost GetMulti=%d SetMulti=%d Get=%d; want 2/0/0", h.getMulti, h.setMulti, h.other)
	}
	h.getMulti, h.setMulti = 0, 0
	if _, err := s.Put(ctx, f, []byte(`"v"`)); err != nil {
		t.Fatal(err)
	}
	if h.getMulti != 1 || h.setMulti != 1 {
		t.Fatalf("put cost GetMulti=%d SetMulti=%d; want 1/1", h.getMulti, h.setMulti)
	}
}

func TestConcurrentInvalidateIsAtomic(t *testing.T) {
	ctx := context.Background()
	s := New(fk2.NewMemoryHandler("memory"))
	f := frag(user42)
	version := func() int64 {
		r, err := s.resolve(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		for _, rt := range r.Tags {
			if rt.Tag.Name() == "user" {
				return rt.Version
			}
		}
		t.Fatal("no user tag")
		return 0
	}
	v0 := version()
	const n = 64
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Invalidate(ctx, user42); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := version() - v0; got != n {
		t.Fatalf("version advanced by %d, want exactly %d", got, n)
	}
}

func TestIncrementTTLOverride(t *testing.T) {
	ctx := context.Background()
	h := fk2.NewMemoryHandler("memory")
	f := frag(user42)
	vkey := func(s *Store) string {
		r, _ := s.resolve(ctx, f)
		for _, rt := range r.Tags {
			if rt.Tag.Name() == "user" {
				return rt.Tag.VersionKey()
			}
		}
		return ""
	}
	// Policy default: 21 days.
	s := New(h)
	if err := s.Invalidate(ctx, user42); err != nil {
		t.Fatal(err)
	}
	d, ok, _ := h.RawTTL(ctx, vkey(s))
	if !ok || d != fk2.DefaultVersionTTL {
		t.Fatalf("policy ttl = %v %v, want %v", d, ok, fk2.DefaultVersionTTL)
	}
	// Override: 90 seconds.
	s2 := New(h, IncrementTTL(fk2.TTLSeconds(90)))
	if err := s2.Invalidate(ctx, user42); err != nil {
		t.Fatal(err)
	}
	d, ok, _ = h.RawTTL(ctx, vkey(s2))
	if !ok || d <= 80*time.Second || d > 90*time.Second {
		t.Fatalf("override ttl = %v %v, want ~90s", d, ok)
	}
}

func TestConfigPassThrough(t *testing.T) {
	ctx := context.Background()
	h := fk2.NewMemoryHandler("memory")
	cfg := fk2.NewConfig()
	s := New(h, Config(cfg))
	f := frag(user42)
	r1, _ := s.resolve(ctx, f)
	cfg.SetEpoch(2) // epoch is read at resolution (spec 12.2)
	r2, _ := s.resolve(ctx, f)
	if r1.Digest == r2.Digest {
		t.Fatal("epoch bump did not change the key")
	}
	v, _ := s.Versions(ctx, f)
	if v[0] != "epoch:global@v2" {
		t.Fatalf("vtags = %v", v)
	}
}

func TestVtagsMatchKeyUsed(t *testing.T) {
	ctx := context.Background()
	s := New(fk2.NewMemoryHandler("memory"))
	f := frag(user42)
	e, err := s.Put(ctx, f, []byte(`1`))
	if err != nil {
		t.Fatal(err)
	}
	r, _ := s.resolve(ctx, f)
	if strings.Join(e.Vtags, ",") != strings.Join(entryVtags(r), ",") || len(r.Vtags()) != len(e.Vtags)+1 {
		t.Fatalf("entry vtags %v != resolved %v (minus epoch)", e.Vtags, r.Vtags())
	}
}

func TestInvalidTagFailsWithoutPanic(t *testing.T) {
	s := New(fk2.NewMemoryHandler("memory"))
	bad := apicore.Tag{Entity: "us\xffer", ID: "1"}
	if _, ok, err := s.Get(context.Background(), frag(bad)); ok || err == nil {
		t.Fatalf("Get = %v, %v; want error", ok, err)
	}
	if err := s.Invalidate(context.Background(), bad); err == nil {
		t.Fatal("Invalidate: want error")
	}
}

// TestRedisHandler runs the hit/miss/invalidate cycle on fk2redis when
// FK_REDIS_ADDR is set (skipped otherwise).
func TestRedisHandler(t *testing.T) {
	addr := os.Getenv("FK_REDIS_ADDR")
	if addr == "" {
		t.Skip("FK_REDIS_ADDR not set")
	}
	ctx := context.Background()
	rc := redis.NewClient(&redis.Options{Addr: addr})
	defer rc.Close()
	s := New(fk2redis.New(rc, "redis"), Prefix("T"+time.Now().Format("150405.000000")))
	f := frag(user42)
	if _, err := s.Put(ctx, f, []byte(`"r"`)); err != nil {
		t.Fatal(err)
	}
	if lk, ok, err := s.Get(ctx, f); err != nil || !ok || lk.Entry.Layer != "redis" {
		t.Fatalf("Get = %+v %v %v", lk, ok, err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _ = s.Invalidate(ctx, user42) }()
	}
	wg.Wait()
	if _, ok, _ := s.Get(ctx, f); ok {
		t.Fatal("hit after invalidate")
	}
}

func TestInvalidateDeduplicatesTags(t *testing.T) {
	ctx := context.Background()
	s := New(fk2.NewMemoryHandler("memory"))
	f := frag(user42)
	version := func() int64 {
		r, err := s.resolve(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		for _, rt := range r.Tags {
			if rt.Tag.Name() == "user" {
				return rt.Version
			}
		}
		t.Fatal("no user tag")
		return 0
	}
	v0 := version()
	if err := s.Invalidate(ctx, user42, user42, user42); err != nil {
		t.Fatal(err)
	}
	if got := version() - v0; got != 1 {
		t.Fatalf("duplicate tags in one Invalidate bumped %d times, want 1", got)
	}
}
