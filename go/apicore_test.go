package apicore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"testing"
)

func fixturesDir(t *testing.T) string {
	t.Helper()
	// go test runs in the package dir (go/); the fixtures live at ../fixtures.
	dir := filepath.Join("..", "fixtures")
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		t.Fatalf("fixtures dir not found at %s", dir)
	}
	return dir
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fixturesDir(t), name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return raw
}

func toMap(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return m
}

// TestGoldenRoundTrip validates, decodes and re-encodes each golden
// envelope fixture; the re-encoded body must be deep-equal to the
// original (key order irrelevant).
func TestGoldenRoundTrip(t *testing.T) {
	goldens := []string{
		"list-success.json",
		"validation-failure.json",
		"dependency-unavailable.json",
		"batch-partial.json",
	}
	for _, name := range goldens {
		t.Run(name, func(t *testing.T) {
			raw := readFixture(t, name)
			if errs := Validate(raw); len(errs) != 0 {
				t.Fatalf("golden failed validation: %v", errs)
			}
			var env Envelope
			if err := json.Unmarshal(raw, &env); err != nil {
				t.Fatalf("decode: %v", err)
			}
			out, err := json.Marshal(env)
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			want, got := toMap(t, raw), toMap(t, out)
			if !reflect.DeepEqual(want, got) {
				wj, _ := json.Marshal(want)
				gj, _ := json.Marshal(got)
				t.Fatalf("round-trip drift:\n want: %s\n got:  %s", wj, gj)
			}
		})
	}
}

// TestProblemJSONGoldenRoundTrip: problem-json.json is a bare RFC 9457
// Problem whose extension members detail and request_id have no dedicated
// struct field; the passthrough fields must round-trip them untouched.
func TestProblemJSONGoldenRoundTrip(t *testing.T) {
	raw := readFixture(t, "problem-json.json")
	var p Problem
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("decode: %v", err)
	}
	out, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	want, got := toMap(t, raw), toMap(t, out)
	if !reflect.DeepEqual(want, got) {
		wj, _ := json.Marshal(want)
		gj, _ := json.Marshal(got)
		t.Fatalf("round-trip drift:\n want: %s\n got:  %s", wj, gj)
	}
}

// TestInvalidFixtures: every fixture under invalid/ must fail validation
// with at least one error citing the SPEC.md section named in the
// manifest reason.
func TestInvalidFixtures(t *testing.T) {
	var manifest map[string]struct {
		Expect string `json:"expect"`
		Reason string `json:"reason"`
	}
	mraw := readFixture(t, filepath.Join("invalid", "manifest.json"))
	if err := json.Unmarshal(mraw, &manifest); err != nil {
		t.Fatalf("manifest: %v", err)
	}
	sectionRE := regexp.MustCompile(`section (\d+(?:\.\d+)?)`)
	for name, entry := range manifest {
		t.Run(name, func(t *testing.T) {
			if entry.Expect != "reject" {
				t.Skipf("expect %q", entry.Expect)
			}
			raw := readFixture(t, filepath.Join("invalid", name))
			errs := Validate(raw)
			if len(errs) == 0 {
				t.Fatalf("invalid fixture passed validation")
			}
			m := sectionRE.FindStringSubmatch(entry.Reason)
			if m == nil {
				t.Fatalf("manifest reason names no section: %s", entry.Reason)
			}
			for _, e := range errs {
				if e.Section == m[1] {
					return
				}
			}
			t.Fatalf("no validation error cites section %s; got %v", m[1], errs)
		})
	}
}

// TestArgRoundTrip: every Arg shape (plain values, ref strings and typed
// {t, v} objects) must re-encode to its exact original JSON shape.
func TestArgRoundTrip(t *testing.T) {
	cases := []string{
		`"plain"`,
		`"ref.user.u_8Hk2p"`,
		`64`,
		`true`,
		`null`,
		`{"t":"datetime","v":"2026-12-31T00:00:00Z"}`,
		`{"t":"date","v":"2026-12-31"}`,
		`{"t":"money","v":{"amount":"12.50","currency":"USD"}}`,
		`{"t":"plural","v":3}`,
		`{"t":"ref","v":{"kind":"user","id":"u_8Hk2p"}}`,
		`{"t":"redacted","v":null}`,
	}
	for _, in := range cases {
		var a Arg
		if err := json.Unmarshal([]byte(in), &a); err != nil {
			t.Fatalf("decode %s: %v", in, err)
		}
		out, err := json.Marshal(a)
		if err != nil {
			t.Fatalf("encode %s: %v", in, err)
		}
		var want, got any
		_ = json.Unmarshal([]byte(in), &want)
		_ = json.Unmarshal(out, &got)
		if !reflect.DeepEqual(want, got) {
			t.Fatalf("arg %s round-tripped as %s", in, out)
		}
	}
}

func mustProblem(t *testing.T, code string, opts ...ProblemOption) Problem {
	t.Helper()
	p, err := NewProblem(code, opts...)
	if err != nil {
		t.Fatalf("NewProblem(%s): %v", code, err)
	}
	return p
}

func mustOne(t *testing.T, res any) Envelope {
	t.Helper()
	env, err := One(res)
	if err != nil {
		t.Fatalf("One: %v", err)
	}
	return env
}

func mustList(t *testing.T, items any, page *Page) Envelope {
	t.Helper()
	env, err := List(items, page)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	return env
}

func mustFailure(t *testing.T, kind string, data any, issues []Problem, opts ...Option) Envelope {
	t.Helper()
	env, err := Failure(kind, data, issues, opts...)
	if err != nil {
		t.Fatalf("Failure: %v", err)
	}
	return env
}

func mustBatch(t *testing.T, items []BatchItem) Envelope {
	t.Helper()
	env, err := FromBatch(items)
	if err != nil {
		t.Fatalf("FromBatch: %v", err)
	}
	return env
}

// TestKindDerivation covers section 5.2: one resource, single-kind list
// and a mixed list whose kinds are alphabetical with no spaces.
func TestKindDerivation(t *testing.T) {
	one := mustOne(t, Resource{Kind: "user", Ref: "ref.user.u_1", Version: "1"})
	if one.Kind != "user" {
		t.Fatalf("One kind = %q, want user", one.Kind)
	}
	list := mustList(t, []Resource{{Kind: "user"}, {Kind: "user"}}, &Page{Limit: 10, Self: "c1.self"})
	if list.Kind != "list<user>" {
		t.Fatalf("List kind = %q, want list<user>", list.Kind)
	}
	mixed := mustList(t, []any{
		map[string]any{"kind": "robot"},
		map[string]any{"kind": "user"},
	}, nil)
	if mixed.Kind != "list<robot,user>" {
		t.Fatalf("mixed List kind = %q, want list<robot,user>", mixed.Kind)
	}
	empty := mustList(t, []any{}, nil)
	if empty.Kind != "list<any>" {
		t.Fatalf("empty List kind = %q, want list<any>", empty.Kind)
	}
}

// TestCatalogDefaults: NewProblem pulls category/status/retryable/title/
// template from the catalog and rejects unknown codes.
func TestCatalogDefaults(t *testing.T) {
	p := mustProblem(t, "validation.too_long", WithArgs(map[string]Arg{"field": {Raw: "name"}, "max": {Raw: 64}}))
	if p.Category != "validation" || p.Status != 422 || p.Title != "Invalid input" || p.Retryable {
		t.Fatalf("catalog defaults wrong: %+v", p)
	}
	if p.Template == nil || *p.Template != "{field} must be at most {max, number} characters" {
		t.Fatalf("catalog template not applied: %v", p.Template)
	}
	if p.Type != p.Code || p.Severity != SeverityError {
		t.Fatalf("problem defaults wrong: %+v", p)
	}
	if _, err := NewProblem("not.a.catalog_code"); err == nil {
		t.Fatalf("NewProblem accepted an unknown code")
	}
}

// TestFailureDataNilEnforced: the Failure builder refuses non-nil data.
func TestFailureDataNilEnforced(t *testing.T) {
	if _, err := Failure("error", map[string]any{"kind": "user"}, []Problem{mustProblem(t, "validation.required")}); err == nil {
		t.Fatalf("Failure accepted non-nil data")
	}
	if _, err := Failure("error", nil, []Problem{}); err == nil {
		t.Fatalf("Failure accepted an empty issue list")
	}
	env := mustFailure(t, "error", nil, []Problem{mustProblem(t, "validation.required")}, WithStatus(422))
	if env.Status != 422 || env.Data != nil {
		t.Fatalf("Failure envelope wrong: %+v", env)
	}
}

// TestBatchRollupPartial mirrors the section 16.4 example: partial with
// one batch.partial_failure problem carrying {failed, total} args, and the
// built envelope passing validation.
func TestBatchRollupPartial(t *testing.T) {
	items := []BatchItem{
		{Index: 0, Outcome: ItemOutcomeSuccess, Status: 201,
			Data:   map[string]any{"kind": "user", "id": "u_1aB2c", "version": "1"},
			Issues: []Problem{}},
		{Index: 1, Outcome: ItemOutcomeFailure, Status: 409, Data: nil,
			Issues: []Problem{mustProblem(t, "conflict.duplicate", WithIndex(1))}},
	}
	env := mustBatch(t, items)
	if env.Outcome != OutcomePartial || env.Status != 200 || env.Kind != "batch<user>" {
		t.Fatalf("rollup wrong: %+v", env)
	}
	if len(env.Issues) != 1 || env.Issues[0].Code != "batch.partial_failure" {
		t.Fatalf("expected one batch.partial_failure problem, got %+v", env.Issues)
	}
	out, _ := json.Marshal(env.Issues[0].Args)
	var args map[string]any
	if err := json.Unmarshal(out, &args); err != nil {
		t.Fatalf("args: %v", err)
	}
	if args["failed"] != float64(1) || args["total"] != float64(2) {
		t.Fatalf("partial_failure args = %s", out)
	}
	blob, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if errs := Validate(blob); len(errs) != 0 {
		t.Fatalf("built batch envelope invalid: %v", errs)
	}
}

// TestBatchRollupSuccessAndFailure covers the other two section 10.2 rows:
// all-success (200) and all-failed (shared status, or 422 when statuses
// differ, data kept per section 10.1 and validated via the batch
// exemption).
func TestBatchRollupSuccessAndFailure(t *testing.T) {
	ok := func(i int) BatchItem {
		return BatchItem{Index: i, Outcome: ItemOutcomeSuccess, Status: 200,
			Data:   map[string]any{"kind": "user", "id": "u", "version": "1"},
			Issues: []Problem{}}
	}
	env := mustBatch(t, []BatchItem{ok(0), ok(1)})
	if env.Outcome != OutcomeSuccess || env.Status != 200 || len(env.Issues) != 0 {
		t.Fatalf("all-success rollup wrong: %+v", env)
	}
	bad := func(i, status int) BatchItem {
		return BatchItem{Index: i, Outcome: ItemOutcomeFailure, Status: status, Data: nil,
			Issues: []Problem{mustProblem(t, "validation.required", WithIndex(i), WithProblemStatus(status))}}
	}
	all := mustBatch(t, []BatchItem{bad(0, 409), bad(1, 409)})
	if all.Outcome != OutcomeFailure || all.Status != 409 {
		t.Fatalf("all-failed shared-status rollup wrong: %+v", all)
	}
	mixedStatuses := mustBatch(t, []BatchItem{bad(0, 409), bad(1, 422)})
	if mixedStatuses.Status != 422 {
		t.Fatalf("differing item statuses want 422, got %d", mixedStatuses.Status)
	}
	blob, err := json.Marshal(all)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if errs := Validate(blob); len(errs) != 0 {
		t.Fatalf("all-failed batch envelope invalid: %v", errs)
	}
}
