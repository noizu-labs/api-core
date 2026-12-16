// render_test.go — agent-context
// purpose: httptest coverage for the net/http envelope writer + negotiation
// owns: TestWriteEnvelope*, TestNegotiationMatrix, TestRespond,
//
//	failureEnvelope / successEnvelope fixtures
//
// works-with:
//   - render.go — the unit under test
//   - build.go#Failure / #One — fixtures
//   - codes_gen.go#Codes — codes via NewProblem
//
// invariants: exact header assertions; bodies round-trip Validate; the
//
//	negotiation matrix follows §14.3 rules 1/5.
//
// refreshed: 2026-12-16 api-core-0.1.0-go-nethttp
package apicore

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// failureEnvelope builds the §16.2-style validation failure: one
// validation.too_long error issue, status 422, locale en, request id
// 9Tr3kLm1QaZx (the SPEC.md example id).
func failureEnvelope(t *testing.T) *Envelope {
	t.Helper()
	p, err := NewProblem("validation.too_long",
		WithMessage("name must be at most 64 characters"),
		WithArgs(map[string]Arg{
			"field": {Raw: "name"},
			"max":   {Raw: float64(64)},
		}),
		WithPointer("/name"),
	)
	if err != nil {
		t.Fatalf("NewProblem: %v", err)
	}
	env, err := Failure("error", nil, []Problem{p},
		WithStatus(422),
		WithMeta(Meta{
			Request: RequestMeta{ID: "9Tr3kLm1QaZx", ReceivedAt: "2026-12-16T07:38:10Z", DurationMs: 4},
			Cache:   nil,
			Locale:  "en",
		}),
	)
	if err != nil {
		t.Fatalf("Failure: %v", err)
	}
	return &env
}

// successEnvelope builds a §9.2-style POST create response with one user
// resource so the ETag and Location paths are exercised.
func successEnvelope(t *testing.T) *Envelope {
	t.Helper()
	env, err := One(Resource{Kind: "user", Ref: "u_8Hk2p", Version: "v7"},
		WithStatus(201),
		WithMeta(Meta{
			Request: RequestMeta{ID: "KcB47Xq9mPz2", ReceivedAt: "2026-12-16T07:38:10Z", DurationMs: 4},
			Cache:   nil,
			Locale:  "en",
		}),
	)
	if err != nil {
		t.Fatalf("One: %v", err)
	}
	return &env
}

func newRecorder() *httptest.ResponseRecorder { return httptest.NewRecorder() }

func newJSONRequest(accept string) *http.Request {
	r := httptest.NewRequest(http.MethodPatch, "/users/u_8Hk2p", nil)
	if accept != "" {
		r.Header.Set("Accept", accept)
	}
	return r
}

func TestWriteEnvelopeValidationFailure(t *testing.T) {
	env := failureEnvelope(t)
	rr := newRecorder()
	if err := WriteEnvelope(rr, newJSONRequest(""), env); err != nil {
		t.Fatalf("WriteEnvelope: %v", err)
	}
	res := rr.Result()
	if res.StatusCode != 422 {
		t.Errorf("status = %d, want 422", res.StatusCode)
	}
	if got, want := res.Header.Get("Content-Type"), "application/json"; got != want {
		t.Errorf("Content-Type = %q, want %q", got, want)
	}
	if got, want := res.Header.Get("Content-Language"), "en"; got != want {
		t.Errorf("Content-Language = %q, want %q", got, want)
	}
	if got, want := res.Header.Get("Vary"), "Accept, Accept-Language, Authorization"; got != want {
		t.Errorf("Vary = %q, want %q (§14.3 order)", got, want)
	}
	if got := res.Header.Get("X-Request-Id"); got != "9Tr3kLm1QaZx" {
		t.Errorf("X-Request-Id = %q, want 9Tr3kLm1QaZx", got)
	}
	if got := res.Header.Get("ETag"); got != "" {
		t.Errorf("ETag = %q, want absent on failure (data nil)", got)
	}
	if got := res.Header.Get("Retry-After"); got != "" {
		t.Errorf("Retry-After = %q, want absent without retry_after_s", got)
	}
	if got := res.Header.Get("Deprecation"); got != "" {
		t.Errorf("Deprecation = %q, want absent", got)
	}
	body := rr.Body.Bytes()
	if errs := Validate(body); len(errs) > 0 {
		t.Errorf("Validate(body) = %v, want empty", errs)
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if m["outcome"] != "failure" || m["status"] != float64(422) {
		t.Errorf("outcome/status = %v/%v, want failure/422", m["outcome"], m["status"])
	}
	meta := m["meta"].(map[string]any)
	req := meta["request"].(map[string]any)
	if req["id"] != "9Tr3kLm1QaZx" {
		t.Errorf("meta.request.id = %v, want 9Tr3kLm1QaZx", req["id"])
	}
}

func TestWriteEnvelopeETagQuoting(t *testing.T) {
	env := successEnvelope(t)
	rr := newRecorder()
	if err := WriteEnvelope(rr, newJSONRequest(""), env); err != nil {
		t.Fatalf("WriteEnvelope: %v", err)
	}
	res := rr.Result()
	if got, want := res.Header.Get("ETag"), `"v7"`; got != want {
		t.Errorf("ETag = %q, want %q (quoted version, §14)", got, want)
	}
	if got := res.Header.Get("Location"); got != "" {
		t.Errorf("Location = %q, want empty without WithLocation", got)
	}
}

func TestWriteEnvelopeLocationOption(t *testing.T) {
	env := successEnvelope(t)
	rr := newRecorder()
	if err := WriteEnvelope(rr, newJSONRequest(""), env, WithLocation("/users/u_8Hk2p")); err != nil {
		t.Fatalf("WriteEnvelope: %v", err)
	}
	if got, want := rr.Result().Header.Get("Location"), "/users/u_8Hk2p"; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}
}

func TestWriteEnvelopeRetryAfter(t *testing.T) {
	p, err := NewProblem("rate_limit.exceeded",
		WithMessage("too many requests"),
		WithRetryable(true),
		WithRetryAfterS(30),
	)
	if err != nil {
		t.Fatalf("NewProblem: %v", err)
	}
	env, err := Failure("error", nil, []Problem{p},
		WithStatus(429),
		WithMeta(Meta{Request: RequestMeta{ID: "R3tryAft30Qa", ReceivedAt: "2026-12-16T07:38:10Z", DurationMs: 4}, Locale: "en"}),
	)
	if err != nil {
		t.Fatalf("Failure: %v", err)
	}
	rr := newRecorder()
	if err := WriteEnvelope(rr, newJSONRequest(""), &env); err != nil {
		t.Fatalf("WriteEnvelope: %v", err)
	}
	if got, want := rr.Result().Header.Get("Retry-After"), "30"; got != want {
		t.Errorf("Retry-After = %q, want %q (§8.1 rule 2)", got, want)
	}
}

func TestWriteEnvelopeDeprecation(t *testing.T) {
	// Failure requires >=1 error issue (§6.1), so both fixtures pair the
	// deprecation issue with a validation.too_long error.
	errP, err := NewProblem("validation.too_long", WithMessage("name must be at most 64 characters"))
	if err != nil {
		t.Fatalf("NewProblem: %v", err)
	}
	t.Run("with date arg", func(t *testing.T) {
		dep, err := NewProblem("validation.too_long", WithSeverity(SeverityDeprecation),
			WithMessage("field will be removed"),
			WithArgs(map[string]Arg{"date": {Raw: "2027-06-01"}}),
		)
		if err != nil {
			t.Fatalf("NewProblem: %v", err)
		}
		env, err := Failure("error", nil, []Problem{errP, dep},
			WithStatus(422),
			WithMeta(Meta{Request: RequestMeta{ID: "D3pr3ca7ion01", ReceivedAt: "2026-12-16T07:38:10Z", DurationMs: 4}, Locale: "en"}),
		)
		if err != nil {
			t.Fatalf("Failure: %v", err)
		}
		rr := newRecorder()
		if err := WriteEnvelope(rr, newJSONRequest(""), &env); err != nil {
			t.Fatalf("WriteEnvelope: %v", err)
		}
		if got, want := rr.Result().Header.Get("Deprecation"), "2027-06-01"; got != want {
			t.Errorf("Deprecation = %q, want %q (§14)", got, want)
		}
	})

	t.Run("without date arg omits header", func(t *testing.T) {
		dep, err := NewProblem("validation.too_long", WithSeverity(SeverityDeprecation), WithMessage("field will be removed"))
		if err != nil {
			t.Fatalf("NewProblem: %v", err)
		}
		env, err := Failure("error", nil, []Problem{errP, dep},
			WithStatus(422),
			WithMeta(Meta{Request: RequestMeta{ID: "D3pr3ca7ion02", ReceivedAt: "2026-12-16T07:38:10Z", DurationMs: 4}, Locale: "en"}),
		)
		if err != nil {
			t.Fatalf("Failure: %v", err)
		}
		rr := newRecorder()
		if err := WriteEnvelope(rr, newJSONRequest(""), &env); err != nil {
			t.Fatalf("WriteEnvelope: %v", err)
		}
		if got := rr.Result().Header.Get("Deprecation"); got != "" {
			t.Errorf("Deprecation = %q, want omitted without args date", got)
		}
	})
}

func TestNegotiationMatrix(t *testing.T) {
	t.Run("failure problem+json only", func(t *testing.T) {
		rr := newRecorder()
		env := failureEnvelope(t)
		handled, err := NegotiateProblem(rr, newJSONRequest("application/problem+json"), env)
		if err != nil {
			t.Fatalf("NegotiateProblem: %v", err)
		}
		if !handled {
			t.Fatal("negotiation declined a failure for problem+json-only accept")
		}
		res := rr.Result()
		if got, want := res.Header.Get("Content-Type"), "application/problem+json"; got != want {
			t.Errorf("Content-Type = %q, want %q", got, want)
		}
		if res.StatusCode != 422 {
			t.Errorf("status = %d, want 422 (envelope status, ruling 4)", res.StatusCode)
		}
		var body map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		for _, key := range []string{"type", "code", "category", "severity", "status", "title", "message", "detail", "args", "retryable", "request_id"} {
			if _, ok := body[key]; !ok {
				t.Errorf("problem body missing member %q", key)
			}
		}
		if _, ok := body["meta"]; ok {
			t.Error("problem body has meta member; §14.3 rule 4 forbids it")
		}
		if body["detail"] != body["message"] {
			t.Errorf("detail = %v, want same value as message (§14.3 rule 3)", body["detail"])
		}
		if body["request_id"] != "9Tr3kLm1QaZx" {
			t.Errorf("request_id = %v, want 9Tr3kLm1QaZx", body["request_id"])
		}
	})

	t.Run("failure both accepts -> envelope", func(t *testing.T) {
		rr := newRecorder()
		env := failureEnvelope(t)
		handled, err := NegotiateProblem(rr, newJSONRequest("application/json, application/problem+json"), env)
		if err != nil {
			t.Fatalf("NegotiateProblem: %v", err)
		}
		if handled {
			t.Fatal("negotiated with both accepts; §14.3 rule 1 requires the envelope")
		}
		_ = rr
	})

	t.Run("failure json with params counts as json -> envelope", func(t *testing.T) {
		rr := newRecorder()
		env := failureEnvelope(t)
		handled, err := NegotiateProblem(rr, newJSONRequest("application/problem+json, application/json;charset=utf-8"), env)
		if err != nil {
			t.Fatalf("NegotiateProblem: %v", err)
		}
		if handled {
			t.Fatal("negotiated although application/json (with params) present; ruling 3")
		}
	})

	t.Run("success problem+json only -> envelope", func(t *testing.T) {
		rr := newRecorder()
		env := successEnvelope(t)
		handled, err := NegotiateProblem(rr, newJSONRequest("application/problem+json"), env)
		if err != nil {
			t.Fatalf("NegotiateProblem: %v", err)
		}
		if handled {
			t.Fatal("negotiated a success envelope; §14.3 rule 5 forbids it")
		}
	})
}

func TestRespond(t *testing.T) {
	t.Run("respond prefers problem+json on failure", func(t *testing.T) {
		rr := newRecorder()
		env := failureEnvelope(t)
		if err := Respond(rr, newJSONRequest("application/problem+json"), env); err != nil {
			t.Fatalf("Respond: %v", err)
		}
		if got, want := rr.Result().Header.Get("Content-Type"), "application/problem+json"; got != want {
			t.Errorf("Content-Type = %q, want %q", got, want)
		}
	})

	t.Run("respond writes envelope by default", func(t *testing.T) {
		rr := newRecorder()
		env := failureEnvelope(t)
		if err := Respond(rr, newJSONRequest(""), env); err != nil {
			t.Fatalf("Respond: %v", err)
		}
		if got, want := rr.Result().Header.Get("Content-Type"), "application/json"; got != want {
			t.Errorf("Content-Type = %q, want %q", got, want)
		}
	})
}
