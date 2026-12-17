package apicore

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type vec04 struct {
	Fetch []struct {
		Name  string `json:"name"`
		Input struct {
			Scope    bool   `json:"scope"`
			Disabled bool   `json:"disabled"`
			Store    bool   `json:"store"`
			Bypass   bool   `json:"bypass"`
			Get      string `json:"get"`
			Decode   string `json:"decode"`
			Compute  string `json:"compute"`
			Put      string `json:"put"`
		} `json:"input"`
		Expect struct {
			ComputeCalls      int     `json:"compute_calls"`
			PutCalls          int     `json:"put_calls"`
			RecordedStatus    *string `json:"recorded_status"`
			RecordedSynthetic bool    `json:"recorded_synthetic"`
			Result            string  `json:"result"`
		} `json:"expect"`
	} `json:"fetch"`
	Invalidate []struct {
		Name  string `json:"name"`
		Input struct {
			Scope       bool   `json:"scope"`
			Invalidator string `json:"invalidator"`
			Purger      string `json:"purger"`
			Tags        []struct {
				Entity string `json:"entity"`
				ID     string `json:"id"`
			} `json:"tags"`
		} `json:"input"`
		Expect struct {
			InvalidatorCalls int      `json:"invalidator_calls"`
			PurgeCalls       int      `json:"purge_calls"`
			PurgeKeys        []string `json:"purge_keys"`
			Error            *string  `json:"error"`
		} `json:"expect"`
	} `json:"invalidate"`
	Render []struct {
		Name  string `json:"name"`
		Input struct {
			Scope           bool    `json:"scope"`
			Option          *string `json:"option"`
			HandlerMeta     bool    `json:"handler_meta"`
			Entries         int     `json:"entries"`
			SurrogateOption *string `json:"surrogate_option"`
		} `json:"input"`
		Expect struct {
			MetaCache string `json:"meta_cache"`
			Surrogate string `json:"surrogate"`
		} `json:"expect"`
	} `json:"render"`
	RevalidateETag []struct {
		Name  string   `json:"name"`
		Vtags []string `json:"vtags"`
		ETag  string   `json:"etag"`
	} `json:"revalidate_etag"`
	RevalidateMatch []struct {
		Name        string  `json:"name"`
		IfNoneMatch *string `json:"if_none_match"`
		ETag        string  `json:"etag"`
		NotModified bool    `json:"not_modified"`
	} `json:"revalidate_match"`
}

var errFake = errors.New("fake")

// fakeStore is configured from a vector case's input.
type fakeStore struct {
	get, decode, put string
	gets, puts       int32
	versions         []string
	versionsErr      error
}

func (f *fakeStore) Get(context.Context, Fragment) (CacheLookup, bool, error) {
	atomic.AddInt32(&f.gets, 1)
	switch f.get {
	case "error":
		return CacheLookup{}, false, errFake
	case "hit":
		val := []byte(`"cached"`)
		if f.decode == "error" {
			val = []byte(`{not json`)
		}
		return CacheLookup{Value: val, Entry: CacheEntry{Status: "hit", Layer: "fake", StoredAt: "2026-12-17T12:00:00Z", Invalidation: []string{"ttl"}, OriginRequestID: "orig", Vtags: []string{"x:1@v1"}}}, true, nil
	}
	return CacheLookup{}, false, nil
}

func (f *fakeStore) Put(context.Context, Fragment, []byte) (CacheEntry, error) {
	atomic.AddInt32(&f.puts, 1)
	if f.put == "error" {
		return CacheEntry{}, errFake
	}
	return CacheEntry{Status: "miss", Layer: "fake", StoredAt: "2026-12-17T12:00:00Z", Invalidation: []string{"ttl"}, OriginRequestID: "orig", Vtags: []string{"x:1@v1"}}, nil
}

type fakeVersionedStore struct {
	fakeStore
}

func (f *fakeVersionedStore) Versions(context.Context, Fragment) ([]string, error) {
	return f.versions, f.versionsErr
}

type fakeInv struct {
	calls int
	err   error
}

func (f *fakeInv) Invalidate(context.Context, ...Tag) error { f.calls++; return f.err }

type fakePurger struct {
	calls int
	keys  []string
	err   error
}

func (f *fakePurger) Purge(_ context.Context, keys []string) error {
	f.calls++
	f.keys = keys
	return f.err
}

var fixedNow = time.Date(2026, 12, 17, 12, 0, 30, 0, time.UTC)

func testRequest(bypass bool) *http.Request {
	r := httptest.NewRequest("GET", "/x", nil)
	if bypass {
		r.Header.Set("Cache-Control", "no-cache")
	}
	return r
}

func TestVectors04Fetch(t *testing.T) {
	var v vec04
	loadVectors(t, "cache-0.4.json", &v)
	if len(v.Fetch) == 0 {
		t.Fatal("no fetch vectors")
	}
	for _, c := range v.Fetch {
		t.Run(c.Name, func(t *testing.T) {
			in := c.Input
			fs := &fakeStore{get: in.Get, decode: in.Decode, put: in.Put}
			cache := Cache{Now: func() time.Time { return fixedNow }}
			if in.Store {
				cache.Stores = map[string]Store{"": fs}
			}
			r := testRequest(in.Bypass)
			ctx := r.Context()
			var scope *CacheScope
			if in.Scope {
				scope = NewCacheScope(cache, r)
				if in.Disabled {
					scope.Disable()
				}
				ctx = WithCacheScope(ctx, scope)
			}
			computes := 0
			got, err := Fetch(ctx, Fragment{Name: "f"}, func() (string, error) {
				computes++
				if in.Compute == "error" {
					return "", errFake
				}
				return "computed", nil
			})
			result := got
			if err != nil {
				result = "error"
			}
			e := c.Expect
			if computes != e.ComputeCalls {
				t.Errorf("compute calls = %d, want %d", computes, e.ComputeCalls)
			}
			if int(fs.puts) != e.PutCalls {
				t.Errorf("put calls = %d, want %d", fs.puts, e.PutCalls)
			}
			if result != e.Result {
				t.Errorf("result = %q, want %q", result, e.Result)
			}
			var entries []CacheEntry
			if scope != nil {
				entries = scope.Entries()
			}
			if e.RecordedStatus == nil {
				if len(entries) != 0 {
					t.Fatalf("recorded %v, want nothing", entries)
				}
				return
			}
			if len(entries) != 1 {
				t.Fatalf("recorded %d entries, want 1", len(entries))
			}
			ent := entries[0]
			if ent.Status != *e.RecordedStatus {
				t.Errorf("status = %q, want %q", ent.Status, *e.RecordedStatus)
			}
			synthetic := ent.Layer == "default" && len(ent.Vtags) == 0 && len(ent.Invalidation) == 0
			if synthetic != e.RecordedSynthetic {
				t.Errorf("synthetic = %v, want %v (entry %+v)", synthetic, e.RecordedSynthetic, ent)
			}
			if e.RecordedSynthetic {
				if ent.ExpiresAt != nil || ent.TTLS != nil || ent.StoredAt != "2026-12-17T12:00:30Z" || ent.OriginRequestID != "unknown" {
					t.Errorf("synthetic shape wrong: %+v", ent)
				}
			}
		})
	}
}

func TestVectors04Invalidate(t *testing.T) {
	var v vec04
	loadVectors(t, "cache-0.4.json", &v)
	for _, c := range v.Invalidate {
		t.Run(c.Name, func(t *testing.T) {
			in := c.Input
			inv, pg := &fakeInv{}, &fakePurger{}
			if in.Invalidator == "error" {
				inv.err = errors.New("invalidator")
			}
			if in.Purger == "error" {
				pg.err = errors.New("purger")
			}
			cache := Cache{}
			if in.Invalidator != "none" {
				cache.Invalidator = inv
			}
			if in.Purger != "none" {
				cache.Purger = pg
			}
			r := testRequest(false)
			ctx := r.Context()
			if in.Scope {
				ctx = WithCacheScope(ctx, NewCacheScope(cache, r))
			}
			var tags []Tag
			for _, tg := range in.Tags {
				tags = append(tags, Tag{Entity: tg.Entity, ID: tg.ID})
			}
			err := Invalidate(ctx, tags...)
			e := c.Expect
			switch {
			case e.Error == nil && err != nil:
				t.Errorf("unexpected error %v", err)
			case e.Error != nil && err == nil:
				t.Errorf("want error %q, got nil", *e.Error)
			case e.Error != nil && *e.Error == "no_cache_scope" && !errors.Is(err, ErrNoCacheScope):
				t.Errorf("want ErrNoCacheScope, got %v", err)
			case e.Error != nil && *e.Error != "no_cache_scope" && err.Error() != *e.Error:
				t.Errorf("error = %v, want %q", err, *e.Error)
			}
			if inv.calls != e.InvalidatorCalls || pg.calls != e.PurgeCalls {
				t.Errorf("calls inv=%d purge=%d, want %d/%d", inv.calls, pg.calls, e.InvalidatorCalls, e.PurgeCalls)
			}
			if e.PurgeKeys != nil && !reflect.DeepEqual(pg.keys, e.PurgeKeys) {
				t.Errorf("purge keys = %v, want %v", pg.keys, e.PurgeKeys)
			}
		})
	}
}

func TestVectors04Revalidate(t *testing.T) {
	var v vec04
	loadVectors(t, "cache-0.4.json", &v)
	for _, c := range v.RevalidateETag {
		t.Run("etag/"+c.Name, func(t *testing.T) {
			if got := RevalidateETag(c.Vtags); got != c.ETag {
				t.Errorf("etag = %s, want %s", got, c.ETag)
			}
			// the same through Revalidate and a Versioned store
			st := &fakeVersionedStore{}
			st.versions = c.Vtags
			r := testRequest(false)
			ctx := WithCacheScope(r.Context(), NewCacheScope(Cache{Stores: map[string]Store{"": st}}, r))
			etag, nm, err := Revalidate(ctx, r, Fragment{Name: "f"})
			if err != nil || nm || etag != c.ETag {
				t.Errorf("Revalidate = %q %v %v, want %q false nil", etag, nm, err, c.ETag)
			}
		})
	}
	for _, c := range v.RevalidateMatch {
		t.Run("match/"+c.Name, func(t *testing.T) {
			st := &fakeVersionedStore{}
			r := testRequest(false)
			if c.IfNoneMatch != nil {
				r.Header.Set("If-None-Match", *c.IfNoneMatch)
			}
			// Find vtags whose etag equals c.ETag via the etag table.
			var vt []string
			for _, e := range v.RevalidateETag {
				if e.ETag == c.ETag {
					vt = e.Vtags
				}
			}
			st.versions = vt
			ctx := WithCacheScope(r.Context(), NewCacheScope(Cache{Stores: map[string]Store{"": st}}, r))
			etag, nm, err := Revalidate(ctx, r, Fragment{Name: "f"})
			if err != nil || etag != c.ETag || nm != c.NotModified {
				t.Errorf("Revalidate = %q %v %v, want %q %v", etag, nm, err, c.ETag, c.NotModified)
			}
		})
	}
}

func TestRevalidateDegrades(t *testing.T) {
	r := testRequest(false)
	if e, nm, err := Revalidate(r.Context(), r, Fragment{}); e != "" || nm || err != nil {
		t.Errorf("no scope: %q %v %v", e, nm, err)
	}
	plain := &fakeStore{}
	ctx := WithCacheScope(r.Context(), NewCacheScope(Cache{Stores: map[string]Store{"": plain}}, r))
	if e, nm, err := Revalidate(ctx, r, Fragment{}); e != "" || nm || err != nil {
		t.Errorf("non-versioned: %q %v %v", e, nm, err)
	}
	vs := &fakeVersionedStore{}
	vs.versionsErr = errFake
	ctx = WithCacheScope(r.Context(), NewCacheScope(Cache{Stores: map[string]Store{"": vs}}, r))
	if e, nm, err := Revalidate(ctx, r, Fragment{}); e != "" || nm || err != errFake {
		t.Errorf("versions error: %q %v %v", e, nm, err)
	}
}

func renderEnv(handlerMeta bool) *Envelope {
	env := &Envelope{Outcome: OutcomeSuccess, Status: 200, Kind: "x", Data: map[string]any{"a": 1}, Issues: []Problem{}, Meta: Meta{Request: RequestMeta{ID: "r1"}, APIVersion: "v", Locale: "en"}}
	if handlerMeta {
		env.Meta.Cache = &CacheMeta{Status: "hit", Layer: "handler", StoredAt: "2026-12-17T12:00:00Z", Invalidation: []string{}}
	}
	return env
}

func TestVectors04Render(t *testing.T) {
	var v vec04
	loadVectors(t, "cache-0.4.json", &v)
	for _, c := range v.Render {
		t.Run(c.Name, func(t *testing.T) {
			in := c.Input
			r := testRequest(false)
			if in.Scope {
				s := NewCacheScope(Cache{Now: func() time.Time { return fixedNow }}, r)
				for i := 0; i < in.Entries; i++ {
					s.record(CacheEntry{Status: "hit", Layer: "agg", StoredAt: "2026-12-17T12:00:00Z", Invalidation: []string{}, OriginRequestID: "o", Vtags: []string{"user:42@v1"}})
				}
				r = r.WithContext(WithCacheScope(r.Context(), s))
			}
			var opts []WriteOption
			if in.Option != nil {
				switch *in.Option {
				case "cache_meta":
					opts = append(opts, WithCacheMeta(&CacheMeta{Status: "hit", Layer: "option", StoredAt: "2026-12-17T12:00:00Z", Invalidation: []string{}}))
				case "no_cache_meta":
					opts = append(opts, WithoutCacheMeta())
				default:
					t.Fatalf("unknown option %q", *in.Option)
				}
			}
			if in.SurrogateOption != nil {
				switch *in.SurrogateOption {
				case "explicit":
					opts = append(opts, WithSurrogateKeys([]string{"org:7@v1"}))
				case "without":
					opts = append(opts, WithoutSurrogateKeys())
				default:
					t.Fatalf("unknown surrogate option %q", *in.SurrogateOption)
				}
			}
			w := httptest.NewRecorder()
			if err := Respond(w, r, renderEnv(in.HandlerMeta), opts...); err != nil {
				t.Fatal(err)
			}
			var body struct {
				Meta struct {
					Cache *CacheMeta `json:"cache"`
				} `json:"meta"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			got := "unchanged"
			switch {
			case body.Meta.Cache == nil && (in.Option != nil && *in.Option == "no_cache_meta"):
				got = "null"
			case body.Meta.Cache != nil:
				got = map[string]string{"option": "option", "handler": "handler", "agg": "aggregate"}[body.Meta.Cache.Layer]
			}
			if got != c.Expect.MetaCache {
				t.Errorf("meta.cache = %s, want %s (%s)", got, c.Expect.MetaCache, w.Body.String())
			}
			sk := w.Header().Get("Surrogate-Key")
			wantSK := map[string]string{"auto": "user:42", "explicit": "org:7", "none": ""}[c.Expect.Surrogate]
			if sk != wantSK {
				t.Errorf("Surrogate-Key = %q, want %q", sk, wantSK)
			}
		})
	}
}

func TestCacheTagExplicitBeatsScope(t *testing.T) {
	r := testRequest(false)
	s := NewCacheScope(Cache{}, r)
	s.record(CacheEntry{Status: "hit", Layer: "m", StoredAt: "2026-12-17T12:00:00Z", Vtags: []string{"user:42@v1"}})
	r = r.WithContext(WithCacheScope(r.Context(), s))
	w := httptest.NewRecorder()
	if err := Respond(w, r, renderEnv(false), WithCacheTag([]string{"org:7@v1"})); err != nil {
		t.Fatal(err)
	}
	if w.Header().Get("Cache-Tag") != "org:7" || w.Header().Get("Surrogate-Key") != "" {
		t.Errorf("headers: %v", w.Header())
	}
}

func TestVaryAndVtagsVisibility(t *testing.T) {
	cache := Cache{Policy: allowAll{}}
	r := httptest.NewRequest("GET", "/x?include=cache.vtags", nil)
	r.Header.Set("Cache-Control", "no-cache")
	s := NewCacheScope(cache, r)
	s.record(CacheEntry{Status: "hit", Layer: "m", StoredAt: "2026-12-17T12:00:00Z", Invalidation: []string{}, Vtags: []string{"user:42@v1"}})
	r = r.WithContext(WithCacheScope(r.Context(), s))
	w := httptest.NewRecorder()
	if err := Respond(w, r, renderEnv(false)); err != nil {
		t.Fatal(err)
	}
	if got := w.Header().Get("Vary"); got != "Accept, Accept-Language, Authorization, Cache-Control" {
		t.Errorf("Vary = %q", got)
	}
	if !strings.Contains(w.Body.String(), `"vtags":["user:42@v1"]`) {
		t.Errorf("vtags missing from body: %s", w.Body.String())
	}
	// Default policy hides vtags from the body but still sends the header.
	r2 := httptest.NewRequest("GET", "/x?include=cache.vtags", nil)
	s2 := NewCacheScope(Cache{}, r2)
	s2.record(CacheEntry{Status: "hit", Layer: "m", StoredAt: "2026-12-17T12:00:00Z", Invalidation: []string{}, Vtags: []string{"user:42@v1"}})
	r2 = r2.WithContext(WithCacheScope(r2.Context(), s2))
	w2 := httptest.NewRecorder()
	_ = Respond(w2, r2, renderEnv(false))
	if strings.Contains(w2.Body.String(), "vtags") || w2.Header().Get("Surrogate-Key") != "user:42" {
		t.Errorf("hidden vtags: body=%s hdr=%v", w2.Body.String(), w2.Header())
	}
}

type allowAll struct{}

func (allowAll) AllowBypass(*http.Request) bool { return true }
func (allowAll) AllowVtags(*http.Request) bool  { return true }

type denyBypass struct{ allowAll }

func (denyBypass) AllowBypass(*http.Request) bool { return false }

func TestPolicyDeniesBypass(t *testing.T) {
	r := testRequest(true)
	s := NewCacheScope(Cache{Policy: denyBypass{}}, r)
	if s.Diagnostics().Bypass {
		t.Error("bypass should be denied by policy")
	}
	if !NewCacheScope(Cache{}, r).Diagnostics().Bypass {
		t.Error("default policy allows bypass")
	}
}

func TestNotModifiedEmitsNoMeta(t *testing.T) {
	r := testRequest(false)
	s := NewCacheScope(Cache{}, r)
	s.record(CacheEntry{Status: "hit", Layer: "m", StoredAt: "2026-12-17T12:00:00Z", Vtags: []string{"user:42@v1"}})
	r = r.WithContext(WithCacheScope(r.Context(), s))
	w := httptest.NewRecorder()
	WriteNotModified(w, r, `W/"abc"`)
	if w.Code != 304 || w.Body.Len() != 0 || w.Header().Get("Surrogate-Key") != "" {
		t.Errorf("304: code=%d body=%q hdr=%v", w.Code, w.Body.String(), w.Header())
	}
}

func TestWithoutCacheContext(t *testing.T) {
	r := testRequest(false)
	fs := &fakeStore{get: "miss", put: "ok"}
	s := NewCacheScope(Cache{Stores: map[string]Store{"": fs}}, r)
	ctx := WithCacheScope(r.Context(), s)
	_, _ = Fetch(WithoutCache(ctx), Fragment{Name: "f"}, func() (int, error) { return 1, nil })
	if len(s.Entries()) != 0 || fs.gets != 0 {
		t.Error("WithoutCache must skip the store and record nothing")
	}
	_, _ = Fetch(ctx, Fragment{Name: "f"}, func() (int, error) { return 1, nil })
	if len(s.Entries()) != 1 {
		t.Error("parent ctx must still cache")
	}
}

func TestCacheMiddlewareInstallsScope(t *testing.T) {
	var got *CacheScope
	h := RequestIDMiddleware(CacheMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = CacheScopeFrom(r.Context())
	}), Cache{}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if got == nil || got.RequestID() == "unknown" || got.RequestID() == "" {
		t.Fatalf("scope %v", got)
	}
	if _, ok := CacheScopeFrom(context.Background()); ok {
		t.Error("no scope expected on a bare context")
	}
}

// --- MemoryStore ---

func TestMemoryStoreEndToEnd(t *testing.T) {
	clock := fixedNow
	now := func() time.Time { return clock }
	mem := NewMemoryStore(MemoryStoreOptions{Now: now})
	cache := Cache{Stores: map[string]Store{"": mem}, Invalidator: mem, Now: now, Policy: allowAll{}}
	frag := Fragment{Name: "profile", Tags: []Tag{{"user", "42"}}, TTL: 10 * time.Minute}

	computes := 0
	handler := RequestIDMiddleware(CacheMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("bump") != "" {
			if err := Invalidate(r.Context(), Tag{"user", "42"}); err != nil {
				t.Error(err)
			}
		}
		v, err := Fetch(r.Context(), frag, func() (map[string]string, error) {
			computes++
			return map[string]string{"name": "ada"}, nil
		})
		if err != nil {
			t.Error(err)
		}
		env := &Envelope{Outcome: OutcomeSuccess, Status: 200, Kind: "user", Data: v, Issues: []Problem{}, Meta: MetaFromRequest(r, "v")}
		_ = Respond(w, r, env)
	}), cache))

	do := func(url string) (CacheMeta, *httptest.ResponseRecorder) {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("GET", url, nil))
		var b struct {
			Meta struct {
				Cache *CacheMeta `json:"cache"`
			} `json:"meta"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil || b.Meta.Cache == nil {
			t.Fatalf("body %s err %v", rec.Body.String(), err)
		}
		return *b.Meta.Cache, rec
	}

	m1, rec1 := do("/u?include=cache.vtags")
	if m1.Status != "miss" || m1.Layer != "memory" || !reflect.DeepEqual(m1.Vtags, []string{"user:42@v1"}) || computes != 1 {
		t.Fatalf("miss: %+v computes=%d", m1, computes)
	}
	if rec1.Header().Get("Surrogate-Key") != "user:42" {
		t.Errorf("Surrogate-Key = %q", rec1.Header().Get("Surrogate-Key"))
	}
	if m1.TTLS == nil || *m1.TTLS != 600 || !reflect.DeepEqual(m1.Invalidation, []string{"ttl", "vtag"}) {
		t.Errorf("ttl/invalidation: %+v", m1)
	}

	clock = clock.Add(5 * time.Second)
	m2, _ := do("/u?include=cache.vtags")
	if m2.Status != "hit" || computes != 1 || m2.AgeS != 5 || m2.StoredAt != "2026-12-17T12:00:30Z" {
		t.Fatalf("hit: %+v computes=%d", m2, computes)
	}

	m3, rec3 := do("/u?include=cache.vtags&bump=1")
	if m3.Status != "miss" || computes != 2 || !reflect.DeepEqual(m3.Vtags, []string{"user:42@v2"}) {
		t.Fatalf("after invalidate: %+v computes=%d", m3, computes)
	}
	if rec3.Header().Get("Surrogate-Key") != "user:42" {
		t.Errorf("Surrogate-Key after bump = %q", rec3.Header().Get("Surrogate-Key"))
	}

	// Expiry: past the TTL the entry is a miss again.
	clock = clock.Add(11 * time.Minute)
	m4, _ := do("/u?include=cache.vtags")
	if m4.Status != "miss" || computes != 3 {
		t.Fatalf("expired: %+v computes=%d", m4, computes)
	}
}

func TestMemoryStoreRevalidate(t *testing.T) {
	mem := NewMemoryStore(MemoryStoreOptions{})
	r := testRequest(false)
	ctx := WithCacheScope(r.Context(), NewCacheScope(Cache{Stores: map[string]Store{"": mem}, Invalidator: mem}, r))
	f := Fragment{Name: "p", Tags: []Tag{{"user", "42"}, {"org", "7"}}}
	etag, nm, err := Revalidate(ctx, r, f)
	if err != nil || nm || etag != RevalidateETag([]string{"user:42@v1", "org:7@v1"}) {
		t.Fatalf("etag %q %v %v", etag, nm, err)
	}
	r.Header.Set("If-None-Match", etag)
	if _, nm, _ := Revalidate(ctx, r, f); !nm {
		t.Error("expected 304 match")
	}
	_ = Invalidate(ctx, Tag{"user", "42"})
	if e2, nm, _ := Revalidate(ctx, r, f); nm || e2 == etag {
		t.Errorf("etag must change after invalidate: %q", e2)
	}
}

func TestMemoryStoreKeyIgnoresTagOrder(t *testing.T) {
	mem := NewMemoryStore(MemoryStoreOptions{})
	ctx := context.Background()
	_, _ = mem.Put(ctx, Fragment{Name: "n", Tags: []Tag{{"a", "1"}, {"b", "2"}}}, []byte("v"))
	lk, ok, _ := mem.Get(ctx, Fragment{Name: "n", Tags: []Tag{{"b", "2"}, {"a", "1"}, {"a", "1"}}})
	if !ok || string(lk.Value) != "v" || lk.Entry.Status != "hit" {
		t.Errorf("get: %v %+v", ok, lk)
	}
}

// --- concurrency ---

func TestConcurrentFetchRecordsAll(t *testing.T) {
	mem := NewMemoryStore(MemoryStoreOptions{})
	r := testRequest(false)
	s := NewCacheScope(Cache{Stores: map[string]Store{"": mem}}, r)
	ctx := WithCacheScope(r.Context(), s)
	const n = 64
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			f := Fragment{Name: "f", Tags: []Tag{{"user", "1"}}}
			if _, err := Fetch(ctx, f, func() (int, error) { return i, nil }); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	if got := len(s.Entries()); got != n {
		t.Errorf("recorded %d entries, want %d", got, n)
	}
}

func TestMemoryStoreConcurrentInvalidate(t *testing.T) {
	mem := NewMemoryStore(MemoryStoreOptions{})
	ctx := context.Background()
	f := Fragment{Name: "f", Tags: []Tag{{"user", "1"}}}
	const n = 100
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(3)
		go func() { defer wg.Done(); _ = mem.Invalidate(ctx, Tag{"user", "1"}) }()
		go func() { defer wg.Done(); _, _ = mem.Put(ctx, f, []byte("x")) }()
		go func() { defer wg.Done(); _, _, _ = mem.Get(ctx, f) }()
	}
	wg.Wait()
	vs, _ := mem.Versions(ctx, f)
	if want := []string{"user:1@v101"}; !reflect.DeepEqual(vs, want) {
		t.Errorf("versions = %v, want %v", vs, want)
	}
}
