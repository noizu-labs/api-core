package fkstore

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/noizu-labs-fragmented-keys/fragmented-keys-go/fragkeys"
	apicore "github.com/noizu-labs/api-core/go"
)

func frag(tags ...apicore.Tag) apicore.Fragment {
	return apicore.Fragment{Name: "user", Tags: tags, TTL: time.Minute}
}

var user42 = apicore.Tag{Entity: "user", ID: "42"}

func TestMissHitInvalidateMiss(t *testing.T) {
	ctx := context.Background()
	s := New(fragkeys.NewMemoryHandler("memory"))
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

var vtagRE = regexp.MustCompile(`^user:42@v\d+(\.\d+)?$`)

func TestVtagsChangeAfterInvalidate(t *testing.T) {
	ctx := context.Background()
	s := New(fragkeys.NewMemoryHandler("memory"))
	f := frag(user42)
	before, err := s.Versions(ctx, f)
	if err != nil || len(before) != 1 || !vtagRE.MatchString(before[0]) {
		t.Fatalf("Versions = %v, %v", before, err)
	}
	again, _ := s.Versions(ctx, f)
	if again[0] != before[0] {
		t.Fatalf("Versions unstable: %v vs %v", before, again)
	}
	if err := s.Invalidate(ctx, user42); err != nil {
		t.Fatal(err)
	}
	after, _ := s.Versions(ctx, f)
	if after[0] == before[0] || !vtagRE.MatchString(after[0]) {
		t.Fatalf("vtag did not change: %v -> %v", before, after)
	}
}

func TestSidecarFields(t *testing.T) {
	h := fragkeys.NewMemoryHandler("memory")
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

	key, _, _ := s.resolve(context.Background(), f)
	raw, ok, _ := h.Get(context.Background(), key+":meta")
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
	h := fragkeys.NewMemoryHandler("memory")
	clock := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	s := New(h, Now(func() time.Time { return clock }))
	f := frag(user42)
	key, _, err := s.resolve(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Set(ctx, key, `{"planted":true}`, time.Minute); err != nil { // "another service" wrote it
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
	h := fragkeys.NewMemoryHandler("memory")
	s := New(h, ReadOnly())
	f := frag(user42)
	e, err := s.Put(ctx, f, []byte(`"x"`))
	if err != nil || e.Status != apicore.CacheStatusMiss || e.OriginRequestID != "unknown" {
		t.Fatalf("Put = %+v, %v", e, err)
	}
	key, _, _ := s.resolve(ctx, f)
	if _, ok, _ := h.Get(ctx, key); ok {
		t.Fatal("ReadOnly wrote the payload")
	}
	if _, ok, _ := h.Get(ctx, key+":meta"); ok {
		t.Fatal("ReadOnly wrote the sidecar")
	}
	if _, ok, _ := s.Get(ctx, f); ok {
		t.Fatal("Get should miss")
	}
}

func TestNoSidecar(t *testing.T) {
	ctx := context.Background()
	h := fragkeys.NewMemoryHandler("memory")
	s := New(h, NoSidecar())
	f := frag(user42)
	if _, err := s.Put(ctx, f, []byte(`1`)); err != nil {
		t.Fatal(err)
	}
	key, _, _ := s.resolve(ctx, f)
	if _, ok, _ := h.Get(ctx, key+":meta"); ok {
		t.Fatal("NoSidecar wrote a sidecar")
	}
	lk, ok, _ := s.Get(ctx, f)
	if !ok || lk.Entry.OriginRequestID != "unknown" || lk.Entry.TTLS != nil {
		t.Fatalf("lookup = %+v", lk)
	}
}

func TestTagOrderIndependence(t *testing.T) {
	ctx := context.Background()
	s := New(fragkeys.NewMemoryHandler("memory"))
	a := frag(apicore.Tag{Entity: "org", ID: "7"}, user42)
	b := frag(user42, apicore.Tag{Entity: "org", ID: "7"}, user42) // reordered and duplicated
	ka, _, _ := s.resolve(ctx, a)
	kb, _, _ := s.resolve(ctx, b)
	if ka != kb {
		t.Fatalf("keys differ: %s vs %s", ka, kb)
	}
	if _, err := s.Put(ctx, a, []byte(`"v"`)); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Get(ctx, b); !ok {
		t.Fatal("reordered fragment missed")
	}
	va, _ := s.Versions(ctx, a)
	vb, _ := s.Versions(ctx, b)
	if strings.Join(va, ",") != strings.Join(vb, ",") || len(va) != 2 {
		t.Fatalf("vtags %v vs %v", va, vb)
	}
}

func TestPrefixAndGroupChangeKey(t *testing.T) {
	ctx := context.Background()
	h := fragkeys.NewMemoryHandler("memory")
	f := frag(user42)
	k1, _, _ := New(h).resolve(ctx, f)
	k2, _, _ := New(h, Prefix("XX")).resolve(ctx, f)
	g := f
	g.Group = "tenant7"
	k3, _, _ := New(h).resolve(ctx, g)
	if k1 == k2 || k1 == k3 {
		t.Fatalf("expected distinct keys, got %s %s %s", k1, k2, k3)
	}
}

func TestRevalidateEtag(t *testing.T) {
	ctx := context.Background()
	s := New(fragkeys.NewMemoryHandler("memory"))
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
	s := New(fragkeys.NewMemoryHandler("memory"))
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
