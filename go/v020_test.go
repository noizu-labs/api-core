package apicore

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOneWithStatus201(t *testing.T) {
	env, err := One(Resource{Kind: "user", Version: "1"}, WithStatus(201))
	if err != nil || env.Status != 201 || env.Outcome != OutcomeSuccess {
		t.Fatalf("got %+v %v", env, err)
	}
	s, _ := Success("user", nil, nil, WithStatus(202))
	if s.Status != 202 {
		t.Fatalf("success status %d", s.Status)
	}
}

func TestEmpty(t *testing.T) {
	env, err := Empty()
	if err != nil {
		t.Fatal(err)
	}
	if env.Outcome != OutcomeSuccess || env.Status != 200 || env.Kind != "empty" || env.Data != nil || env.Pagination != nil || len(env.Issues) != 0 || env.Issues == nil {
		t.Fatalf("got %+v", env)
	}
	env, _ = Empty(WithStatus(204))
	if env.Status != 204 {
		t.Fatal("status override")
	}
}

func TestETagMatches(t *testing.T) {
	cases := []struct {
		inm, v string
		want   bool
	}{
		{`"1"`, "1", true},
		{`W/"1"`, "1", true},
		{`"2", "1"`, "1", true},
		{`*`, "9", true},
		{`"2"`, "1", false},
		{``, "1", false},
		{`"1"`, `"1"`, true},
	}
	for _, c := range cases {
		if got := ETagMatches(c.inm, c.v); got != c.want {
			t.Errorf("ETagMatches(%q,%q)=%v", c.inm, c.v, got)
		}
	}
}

func TestWriteNotModified(t *testing.T) {
	var rec *httptest.ResponseRecorder
	h := RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteNotModified(w, r, "3")
	}))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/x", nil))
	if rec.Code != 304 || rec.Body.Len() != 0 {
		t.Fatalf("code %d body %q", rec.Code, rec.Body.String())
	}
	hd := rec.Header()
	if hd.Get("ETag") != `"3"` || hd.Get("Vary") != varyHeader || hd.Get("X-Request-Id") == "" {
		t.Fatalf("headers %v", hd)
	}
	if _, ok := hd["Content-Type"]; ok {
		t.Fatal("304 must not set Content-Type")
	}
}

func TestMetaFromRequest(t *testing.T) {
	var m Meta
	var id Identity
	h := RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m = MetaFromRequest(r, "2026-12-01")
		id, _ = FromContext(r.Context())
	}))
	req := httptest.NewRequest("GET", "/x", nil)
	req.Header.Set("X-Request-Reason", "because")
	req.Header.Set("X-Request-Device", "dev1")
	req.Header.Set("X-Request-Session", "sess1")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if m.Request.ID == "" || m.Request.ID != id.ID || m.Request.TraceID == "" || m.Request.Reason != "because" ||
		m.Request.DeviceID != "dev1" || m.Request.SessionID != "sess1" || m.Request.ReceivedAt == "" {
		t.Fatalf("request meta %+v", m.Request)
	}
	if m.APIVersion != "2026-12-01" || m.Locale != "en" || m.Cache != nil {
		t.Fatalf("meta %+v", m)
	}
	m2 := MetaFromRequest(httptest.NewRequest("GET", "/", nil), "v", WithLocale("fr"))
	if m2.Locale != "fr" || m2.APIVersion != "v" {
		t.Fatalf("meta %+v", m2)
	}
}

func TestKindWrapping(t *testing.T) {
	items := []any{map[string]any{"kind": "user", "version": "1"}}
	cases := []struct{ in, want string }{{"user", "list<user>"}, {"list<user>", "list<user>"}, {"list<any>", "list<any>"}}
	for _, c := range cases {
		env, _ := List(items, nil, WithKind(c.in))
		if env.Kind != c.want {
			t.Errorf("List %q -> %q", c.in, env.Kind)
		}
	}
	bi := []BatchItem{{Index: 0, Outcome: ItemOutcomeSuccess, Status: 201, Data: map[string]any{"kind": "user"}}}
	for in, want := range map[string]string{"user": "batch<user>", "batch<user>": "batch<user>"} {
		env, _ := FromBatch(bi, WithKind(in))
		if env.Kind != want {
			t.Errorf("Batch %q -> %q", in, env.Kind)
		}
	}
}

func TestBatchKindFirstNonNullData(t *testing.T) {
	failed := mustProblem(t, "validation.required")
	items := []BatchItem{
		{Index: 0, Outcome: ItemOutcomeFailure, Status: 422, Issues: []Problem{failed}},
		{Index: 1, Outcome: ItemOutcomeSuccess, Status: 201, Data: map[string]any{"kind": "user"}, Issues: []Problem{}},
	}
	env, _ := FromBatch(items)
	if env.Kind != "batch<user>" {
		t.Fatalf("kind %q", env.Kind)
	}
	env, _ = FromBatch(items[:1])
	if env.Kind != "batch<any>" {
		t.Fatalf("kind %q", env.Kind)
	}
}

func TestFailureStatusFromIssue(t *testing.T) {
	warn := mustProblem(t, "validation.required", WithSeverity(SeverityWarning), WithProblemStatus(299))
	nf := mustProblem(t, "not_found.resource")
	env, err := Failure("error", nil, []Problem{warn, nf})
	if err != nil || env.Status != nf.Status || nf.Status < 400 {
		t.Fatalf("status %d (issue %d) %v", env.Status, nf.Status, err)
	}
	env, _ = Failure("error", nil, []Problem{nf}, WithStatus(418))
	if env.Status != 418 {
		t.Fatal("explicit status wins")
	}
	zero := nf
	zero.Status = 0
	env, _ = Failure("error", nil, []Problem{zero})
	if env.Status != 500 {
		t.Fatalf("fallback %d", env.Status)
	}
}

func TestWithAllow(t *testing.T) {
	p := mustProblem(t, "request.method_not_allowed")
	env, _ := Failure("error", nil, []Problem{p})
	for _, accept := range []string{"", "application/problem+json"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("PUT", "/x", nil)
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		if err := Respond(rec, req, &env, WithAllow("GET", "POST")); err != nil {
			t.Fatal(err)
		}
		if got := rec.Header().Get("Allow"); got != "GET, POST" {
			t.Errorf("accept %q Allow=%q", accept, got)
		}
	}
}

func TestBatchKindMixed(t *testing.T) {
	f := BatchItem{Index: 0, Outcome: ItemOutcomeFailure, Status: 422, Issues: []Problem{mustProblem(t, "validation.required")}}
	ok := func(i int, k string) BatchItem {
		return BatchItem{Index: i, Outcome: ItemOutcomeSuccess, Status: 201, Data: map[string]any{"kind": k}, Issues: []Problem{}}
	}
	cases := []struct {
		items []BatchItem
		want  string
	}{
		{[]BatchItem{f, ok(1, "user")}, "batch<user>"},
		{[]BatchItem{ok(0, "user"), ok(1, "car")}, "batch<car,user>"},
		{[]BatchItem{f, f}, "batch<any>"},
	}
	for _, c := range cases {
		env, err := FromBatch(c.items)
		if err != nil || env.Kind != c.want {
			t.Errorf("got %q %v want %q", env.Kind, err, c.want)
		}
	}
}
