package apicore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

var errSentinelA = errors.New("sentinel a secret-db-password")

func TestProblemFromError(t *testing.T) {
	registryMu.Lock()
	saved := registry
	registry = nil
	registryMu.Unlock()
	defer func() { registryMu.Lock(); registry = saved; registryMu.Unlock() }()

	RegisterError(errSentinelA, "not_found.resource")
	RegisterError(errSentinelA, "conflict.duplicate") // later registration loses

	own := NewError("conflict.duplicate", WithPointer("/email"))
	cases := []struct {
		name string
		err  error
		code string
	}{
		{"*Error", own, "conflict.duplicate"},
		{"wrapped *Error", fmt.Errorf("ctx: %w", own), "conflict.duplicate"},
		{"deadline", fmt.Errorf("call failed: %w", context.DeadlineExceeded), "dependency.timeout"},
		{"registered", fmt.Errorf("wrap: %w", errSentinelA), "not_found.resource"},
		{"cursor", &CursorError{Code: "request.invalid_cursor"}, "request.invalid_cursor"},
		{"unknown", errors.New("pq: password authentication failed for user admin"), "internal.error"},
		{"nil", nil, "internal.error"},
	}
	for _, c := range cases {
		p := ProblemFromError(c.err)
		if p.Code != c.code {
			t.Errorf("%s: got %s want %s", c.name, p.Code, c.code)
		}
	}
	if p := ProblemFromError(own); p.Pointer == nil || *p.Pointer != "/email" {
		t.Error("NewError options lost")
	}
}

func TestProblemFromErrorNeverLeaks(t *testing.T) {
	secret := "pq: password authentication failed for user admin"
	p := ProblemFromError(errors.New(secret))
	env := FailureFromError(errors.New(secret))
	for _, s := range []string{p.Message, p.Title, env.Issues[0].Message, env.Issues[0].Title} {
		if strings.Contains(s, "password") || strings.Contains(s, "admin") {
			t.Errorf("leaked: %q", s)
		}
	}
	if env.Outcome != OutcomeFailure || env.Status != 500 || env.Data != nil || env.Kind != "error" {
		t.Errorf("%+v", env)
	}
	ne := NewError("internal.error")
	ne.Err = errors.New(secret)
	if p := ProblemFromError(ne); strings.Contains(p.Message, "password") {
		t.Error("underlying Err leaked into problem")
	}
	if !errors.Is(ne, ne.Err) {
		t.Error("Unwrap broken")
	}
}

func TestFailureFromErrorStatusOverride(t *testing.T) {
	env := FailureFromError(NewError("not_found.resource"), WithStatus(410))
	if env.Status != 410 {
		t.Errorf("status %d", env.Status)
	}
}

func TestNewErrorUnknownCode(t *testing.T) {
	e := NewError("nope.nope")
	if e.Problem.Code != "internal.error" || e.Err == nil {
		t.Errorf("%+v", e)
	}
}

func TestRegisterErrorPanicsOnUnknownCode(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("expected panic")
		}
	}()
	RegisterError(errors.New("x"), "nope.nope")
}

func TestFieldIssue(t *testing.T) {
	cases := []struct {
		ptr, code string
		args      map[string]any
		field     string
	}{
		{"/name", "validation.required", nil, "name"},
		{"/address/city", "validation.too_long", map[string]any{"max": 64}, "city"},
		{"/items/2/sku", "validation.too_short", map[string]any{"min": 3}, "sku"},
		{"/a~1b", "validation.format", nil, "a/b"},
		{"/email", "conflict.duplicate", nil, "email"},
		{"/age", "validation.out_of_range", nil, "age"},
	}
	for _, c := range cases {
		p := FieldIssue(c.ptr, c.code, c.args)
		if p.Code != c.code || p.Pointer == nil || *p.Pointer != c.ptr {
			t.Errorf("%s: %+v", c.ptr, p)
		}
		if f, _ := p.Args["field"].Raw.(string); f != c.field {
			t.Errorf("%s: field %q want %q", c.ptr, f, c.field)
		}
		for k := range c.args {
			if _, ok := p.Args[k]; !ok {
				t.Errorf("%s: arg %s lost", c.ptr, k)
			}
		}
	}
	if p := FieldIssue("/x", "validation.invalid", map[string]any{"field": "custom"}); p.Args["field"].Raw != "custom" {
		t.Error("explicit field arg overridden")
	}
	if p := FieldIssue("/x", "bogus.code", nil); p.Code != "validation.invalid" || p.Status != 422 {
		t.Errorf("unknown code fallback: %+v", p)
	}
}

func TestFieldIssueMessageTemplate(t *testing.T) {
	p := FieldIssue("/sku", "validation.too_long", map[string]any{"max": 8})
	if p.Message != "sku must be at most 8 characters" {
		t.Errorf("message %q", p.Message)
	}
	p = FieldIssue("/sku", "validation.too_short", nil)
	if p.Message != "sku must be at least {min, number} characters" {
		t.Errorf("missing arg should stay verbatim: %q", p.Message)
	}
	if p = FieldIssue("/email", "conflict.duplicate", nil); p.Message != p.Title {
		t.Errorf("no template should use title: %q", p.Message)
	}
	if p = FieldIssue("/n", "validation.too_long", map[string]any{"max": 2.5}); p.Message != "n must be at most 2.5 characters" {
		t.Errorf("float: %q", p.Message)
	}
}
