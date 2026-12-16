package apicore

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
)

func loadVectors(t *testing.T, name string, v any) {
	t.Helper()
	b, err := os.ReadFile("../fixtures/vectors/" + name)
	if err != nil {
		t.Fatalf("read vectors: %v", err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("parse vectors: %v", err)
	}
}

type cursorVec struct {
	FilterHash []struct {
		Name   string              `json:"name"`
		Params map[string][]string `json:"params"`
		Hash   string              `json:"hash"`
	} `json:"filter_hash"`
	Encode []struct {
		Name   string `json:"name"`
		Key    string `json:"key"`
		Cursor struct {
			D  string `json:"d"`
			H  string `json:"h"`
			ID string `json:"id"`
			K  []any  `json:"k"`
			P  string `json:"p"`
		} `json:"cursor"`
		Token string `json:"token"`
	} `json:"encode"`
	Decode []struct {
		Name         string   `json:"name"`
		Token        string   `json:"token"`
		Keys         []string `json:"keys"`
		ExpectedHash *string  `json:"expected_hash"`
		Result       string   `json:"result"`
		Cursor       *struct {
			D  string `json:"d"`
			H  string `json:"h"`
			ID string `json:"id"`
			K  []any  `json:"k"`
			P  string `json:"p"`
		} `json:"cursor"`
	} `json:"decode"`
	PageParams []struct {
		Name  string              `json:"name"`
		Query map[string][]string `json:"query"`
		Opts  struct {
			DefaultLimit int `json:"default_limit"`
			MaxLimit     int `json:"max_limit"`
		} `json:"opts"`
		Result *struct {
			Limit  int     `json:"limit"`
			After  *string `json:"after"`
			Before *string `json:"before"`
		} `json:"result"`
		Error string `json:"error"`
	} `json:"page_params"`
}

// normK turns vector numbers (float64) into int64 so they compare with decoded keys.
func normK(k []any) []any {
	out := make([]any, len(k))
	for i, v := range k {
		if f, ok := v.(float64); ok {
			out[i] = int64(f)
		} else {
			out[i] = v
		}
	}
	return out
}

func keysOf(ss []string) [][]byte {
	out := make([][]byte, len(ss))
	for i, s := range ss {
		out[i] = []byte(s)
	}
	return out
}

func TestCursorVectorsFilterHash(t *testing.T) {
	var v cursorVec
	loadVectors(t, "cursor.json", &v)
	if len(v.FilterHash) == 0 {
		t.Fatal("no filter_hash vectors")
	}
	for _, c := range v.FilterHash {
		if got := FilterHash(c.Params); got != c.Hash {
			t.Errorf("%s: got %s want %s", c.Name, got, c.Hash)
		}
	}
	if got := FilterHash(url.Values{"limit": {"5"}}); got != "47DEQpj8HBSa-_TImW-5JA" {
		t.Errorf("url.Values pagination-only should equal the empty hash, got %s", got)
	}
}

func TestCursorVectorsEncode(t *testing.T) {
	var v cursorVec
	loadVectors(t, "cursor.json", &v)
	if len(v.Encode) == 0 {
		t.Fatal("no encode vectors")
	}
	for _, c := range v.Encode {
		cc, err := NewCursorCodec([]byte(c.Key))
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		cur := Cursor{D: c.Cursor.D, H: c.Cursor.H, ID: c.Cursor.ID, K: normK(c.Cursor.K), P: c.Cursor.P}
		got, err := cc.Encode(cur)
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		if got != c.Token {
			t.Errorf("%s:\n got %s\nwant %s", c.Name, got, c.Token)
		}
	}
}

func TestCursorVectorsDecode(t *testing.T) {
	var v cursorVec
	loadVectors(t, "cursor.json", &v)
	if len(v.Decode) == 0 {
		t.Fatal("no decode vectors")
	}
	for _, c := range v.Decode {
		cc, err := NewCursorCodec(keysOf(c.Keys)...)
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		var opts []DecodeOption
		if c.ExpectedHash != nil {
			opts = append(opts, WithExpectedHash(*c.ExpectedHash))
		}
		got, err := cc.Decode(c.Token, opts...)
		if c.Result == "ok" {
			if err != nil {
				t.Errorf("%s: unexpected error %v", c.Name, err)
				continue
			}
			want := Cursor{D: c.Cursor.D, H: c.Cursor.H, ID: c.Cursor.ID, K: normK(c.Cursor.K), P: c.Cursor.P}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s: got %#v want %#v", c.Name, got, want)
			}
			continue
		}
		var ce *CursorError
		if !errors.As(err, &ce) || ce.Code != c.Result {
			t.Errorf("%s: got %v want code %s", c.Name, err, c.Result)
			continue
		}
		p := ce.Problem()
		if p.Code != c.Result || p.Status != 400 {
			t.Errorf("%s: problem %s/%d", c.Name, p.Code, p.Status)
		}
		if strings.Contains(ce.Error(), c.Token) && len(c.Token) > 20 {
			t.Errorf("%s: error text leaks the token", c.Name)
		}
	}
}

func TestCursorVectorsPageParams(t *testing.T) {
	var v cursorVec
	loadVectors(t, "cursor.json", &v)
	if len(v.PageParams) == 0 {
		t.Fatal("no page_params vectors")
	}
	for _, c := range v.PageParams {
		got, err := ParsePageParams(url.Values(c.Query), PageParamsOptions{DefaultLimit: c.Opts.DefaultLimit, MaxLimit: c.Opts.MaxLimit})
		if c.Error != "" {
			var ae *Error
			if !errors.As(err, &ae) || ae.Problem.Code != c.Error {
				t.Errorf("%s: got %v want %s", c.Name, err, c.Error)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.Name, err)
			continue
		}
		if got.Limit != c.Result.Limit || !reflect.DeepEqual(got.After, c.Result.After) || !reflect.DeepEqual(got.Before, c.Result.Before) {
			t.Errorf("%s: got %+v want %+v", c.Name, got, *c.Result)
		}
	}
}

func TestCursorCodecRejectsShortKeys(t *testing.T) {
	if _, err := NewCursorCodec([]byte(strings.Repeat("k", 31))); err == nil {
		t.Error("31-byte key accepted")
	}
	if _, err := NewCursorCodec(); err == nil {
		t.Error("no keys accepted")
	}
	if _, err := NewCursorCodec([]byte(strings.Repeat("k", 32))); err != nil {
		t.Errorf("32-byte key rejected: %v", err)
	}
}

func TestCursorEncodeRejectsBadInput(t *testing.T) {
	cc, _ := NewCursorCodec([]byte(strings.Repeat("k", 32)))
	if _, err := cc.Encode(Cursor{D: "up", ID: "x"}); err == nil {
		t.Error("bad direction accepted")
	}
	if _, err := cc.Encode(Cursor{D: "next", ID: "x", K: []any{1.5}}); err == nil {
		t.Error("float sort key accepted")
	}
	if _, err := cc.Encode(Cursor{D: "next", ID: "x", K: []any{[]any{1}}}); err == nil {
		t.Error("nested sort key accepted")
	}
	// HTML characters and U+2028 are written raw (no \u escapes).
	tok, err := cc.Encode(Cursor{D: "next", ID: "<&>\u2028", K: []any{}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := cc.Decode(tok)
	if err != nil || got.ID != "<&>\u2028" {
		t.Errorf("round trip: %v %q", err, got.ID)
	}
}

func TestPageParamsEdges(t *testing.T) {
	o := PageParamsOptions{DefaultLimit: 20, MaxLimit: 100}
	got, err := ParsePageParams(url.Values{"limit": {"99999999999999999999999"}}, o)
	if err != nil || got.Limit != 100 {
		t.Errorf("overflow should clamp: %+v %v", got, err)
	}
	for _, bad := range []string{"", " 5", "5 ", "-1", "1.5", "٣"} {
		if _, err := ParsePageParams(url.Values{"limit": {bad}}, o); err == nil {
			t.Errorf("limit %q accepted", bad)
		}
	}
}

func TestLinkHeader(t *testing.T) {
	next, prev := "c1.n", "c1.p"
	p := &Page{Limit: 5, Next: &next, Prev: &prev}
	got := LinkHeader("/users?status=active&limit=1&after=zzz", p)
	want := `</users?status=active&after=c1.n&limit=5>; rel="next", </users?status=active&before=c1.p&limit=5>; rel="prev"`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if LinkHeader("/users", &Page{Limit: 5}) != "" || LinkHeader("/users", nil) != "" {
		t.Error("expected empty Link")
	}
	if got := LinkHeader("https://x.test/a", &Page{Limit: 2, Next: &next}); got != `<https://x.test/a?after=c1.n&limit=2>; rel="next"` {
		t.Errorf("absolute: %s", got)
	}
}
