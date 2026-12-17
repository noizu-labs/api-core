package apicore

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
	"time"
)

type cacheVec struct {
	Aggregate []struct {
		Name    string           `json:"name"`
		Now     string           `json:"now"`
		Vtags   bool             `json:"vtags"`
		Entries []vecEntry       `json:"entries"`
		Expect  *json.RawMessage `json:"expect"`
	} `json:"aggregate"`
	Vtags struct {
		Format []struct {
			Entity  string `json:"entity"`
			ID      string `json:"id"`
			Version int    `json:"version"`
			Text    string `json:"version_text"`
			Tag     string `json:"tag"`
		} `json:"format"`
		ParseOK []struct {
			Tag     string `json:"tag"`
			Entity  string `json:"entity"`
			ID      string `json:"id"`
			Version *int   `json:"version"`
			Text    string `json:"version_text"`
		} `json:"parse_ok"`
		ParseError    []string `json:"parse_error"`
		SurrogateKeys struct {
			Vtags        []string `json:"vtags"`
			SurrogateKey string   `json:"surrogate_key"`
			CacheTag     string   `json:"cache_tag"`
		} `json:"surrogate_keys"`
	} `json:"vtags"`
	Diagnostics []struct {
		Name       string              `json:"name"`
		Query      map[string][]string `json:"query"`
		Headers    map[string]string   `json:"headers"`
		AllowVtags bool                `json:"allow_vtags"`
		Expect     struct {
			Items  bool     `json:"items"`
			Vtags  bool     `json:"vtags"`
			Bypass bool     `json:"bypass"`
			Vary   []string `json:"vary"`
		} `json:"expect"`
	} `json:"diagnostics"`
}

type vecEntry struct {
	Status          string   `json:"status"`
	Layer           string   `json:"layer"`
	StoredAt        string   `json:"stored_at"`
	ExpiresAt       *string  `json:"expires_at"`
	TTLS            *int     `json:"ttl_s"`
	Invalidation    []string `json:"invalidation"`
	OriginRequestID string   `json:"origin_request_id"`
	Vtags           []string `json:"vtags"`
}

func (e vecEntry) entry() CacheEntry {
	return CacheEntry{Status: e.Status, Layer: e.Layer, StoredAt: e.StoredAt, ExpiresAt: e.ExpiresAt,
		TTLS: e.TTLS, Invalidation: e.Invalidation, OriginRequestID: e.OriginRequestID, Vtags: e.Vtags}
}

// structural compares two JSON documents by value, not bytes.
func structurallyEqual(t *testing.T, got any, want json.RawMessage) bool {
	t.Helper()
	gb, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var g, w any
	_ = json.Unmarshal(gb, &g)
	_ = json.Unmarshal(want, &w)
	return reflect.DeepEqual(g, w)
}

func TestCacheVectorsAggregate(t *testing.T) {
	var v cacheVec
	loadVectors(t, "cache.json", &v)
	if len(v.Aggregate) == 0 {
		t.Fatal("no aggregate vectors")
	}
	for _, c := range v.Aggregate {
		now, err := time.Parse(time.RFC3339, c.Now)
		if err != nil {
			t.Fatal(err)
		}
		entries := make([]CacheEntry, len(c.Entries))
		for i, e := range c.Entries {
			entries[i] = e.entry()
		}
		got, err := AggregateCache(entries, CacheOptions{Now: now, Vtags: c.Vtags})
		if err != nil {
			t.Errorf("%s: %v", c.Name, err)
			continue
		}
		if c.Expect == nil || string(*c.Expect) == "null" {
			if got != nil {
				t.Errorf("%s: want nil", c.Name)
			}
			continue
		}
		if !structurallyEqual(t, got, *c.Expect) {
			gb, _ := json.Marshal(got)
			t.Errorf("%s:\n got %s\nwant %s", c.Name, gb, *c.Expect)
		}
	}
}

func TestFormatVtagTextRejects(t *testing.T) {
	for _, bad := range []string{"", "1.", ".5", "1.2.3", "1e5", "-1", " 1"} {
		if _, err := FormatVtagText("a", "1", bad); err == nil {
			t.Errorf("FormatVtagText(%q) should fail", bad)
		}
	}
}

func TestCacheVectorsVtags(t *testing.T) {
	var v cacheVec
	loadVectors(t, "cache.json", &v)
	for _, c := range v.Vtags.Format {
		got := ""
		if c.Text != "" {
			var err error
			if got, err = FormatVtagText(c.Entity, c.ID, c.Text); err != nil {
				t.Errorf("format text %s: %v", c.Tag, err)
			}
		} else {
			got = FormatVtag(c.Entity, c.ID, c.Version)
		}
		if got != c.Tag {
			t.Errorf("format %s: got %s", c.Tag, got)
		}
	}
	for _, c := range v.Vtags.ParseOK {
		got, err := ParseVtag(c.Tag)
		want := 0
		if c.Version != nil {
			want = *c.Version
		}
		if err != nil || got != (Vtag{c.Entity, c.ID, want, c.Text}) {
			t.Errorf("parse %s: %+v %v", c.Tag, got, err)
		}
	}
	if len(v.Vtags.ParseError) == 0 {
		t.Fatal("no parse_error vectors")
	}
	for _, tag := range v.Vtags.ParseError {
		if got, err := ParseVtag(tag); err == nil {
			t.Errorf("parse %q should fail, got %+v", tag, got)
		}
	}
	sk := v.Vtags.SurrogateKeys
	if got := SurrogateKeyHeader(sk.Vtags); got != sk.SurrogateKey {
		t.Errorf("surrogate-key: %q want %q", got, sk.SurrogateKey)
	}
	if got := CacheTagHeader(sk.Vtags); got != sk.CacheTag {
		t.Errorf("cache-tag: %q want %q", got, sk.CacheTag)
	}
}

func TestCacheVectorsDiagnostics(t *testing.T) {
	var v cacheVec
	loadVectors(t, "cache.json", &v)
	if len(v.Diagnostics) == 0 {
		t.Fatal("no diagnostics vectors")
	}
	for _, c := range v.Diagnostics {
		r := httptest.NewRequest(http.MethodGet, "/x?"+url.Values(c.Query).Encode(), nil)
		for k, val := range c.Headers {
			r.Header.Set(k, val) // vector header names are lowercase; Set canonicalizes
		}
		got := CacheDiagnostics(r, WithAllowVtags(c.AllowVtags))
		want := Diagnostics{Items: c.Expect.Items, Vtags: c.Expect.Vtags, Bypass: c.Expect.Bypass, Vary: c.Expect.Vary}
		if want.Vary == nil {
			want.Vary = []string{}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v want %+v", c.Name, got, want)
		}
	}
}

func TestCacheExtras(t *testing.T) {
	if m, err := AggregateCache(nil, CacheOptions{}); m != nil || err != nil {
		t.Errorf("empty list: %v %v", m, err)
	}
	if _, err := AggregateCache([]CacheEntry{{Status: "hit", StoredAt: "yesterday"}}, CacheOptions{}); err == nil {
		t.Error("bad stored_at accepted")
	}
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	e := CacheEntry{Status: "hit", Layer: "redis", StoredAt: "2026-12-17T11:59:00Z", OriginRequestID: "r", Vtags: []string{"a:1@v1"}}
	items := []map[string]any{{"id": "1"}, {"id": "2"}}
	out, err := WithItemCache(items, []CacheEntry{e, e}, CacheOptions{Now: now, Vtags: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, touched := items[0]["_cache"]; touched {
		t.Error("input map modified")
	}
	c := out[1]["_cache"].(*CacheMeta)
	if c.AgeS != 60 || c.Invalidation == nil || len(c.Vtags) != 1 {
		t.Errorf("item cache: %+v", c)
	}
	if _, err := WithItemCache(items, []CacheEntry{e}, CacheOptions{Now: now}); err == nil {
		t.Error("length mismatch accepted")
	}
	// no-cache directive ignored when bypass not allowed
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Cache-Control", "no-cache")
	if d := CacheDiagnostics(r, WithAllowBypass(false)); d.Bypass || len(d.Vary) != 0 {
		t.Errorf("bypass should be off: %+v", d)
	}
	if got := SurrogateKeys([]string{"bad", "user:1@v2"}); !reflect.DeepEqual(got, []string{"user:1"}) {
		t.Errorf("invalid vtags should be skipped: %v", got)
	}
}
