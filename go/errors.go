// errors.go — agent-context
// purpose: §3 (contract 0.3) error values -> problems, field validation issues
// owns: Error, NewError, ProblemFromError, RegisterError, FailureFromError, FieldIssue
// works-with:
//   - build.go#NewProblem — every problem is built from the catalog
//   - cursor.go#CursorError — mapped to its catalog problem
//
// invariants: the internal.error fallback NEVER copies err.Error() (it can
//
//	leak internals); registry checked with errors.Is in registration order
//
// refreshed: 2026-12-17 api-core-0.3.0-go
package apicore

import (
	"context"
	"errors"
	"strings"
	"sync"
)

// Error is a Go error that carries a catalog Problem. Err is the optional
// underlying cause; it is logged by callers, never put on the wire.
type Error struct {
	Problem Problem
	Err     error
}

func (e *Error) Error() string {
	s := "apicore: " + e.Problem.Code
	if e.Problem.Message != "" && e.Problem.Message != e.Problem.Title {
		s += ": " + e.Problem.Message
	}
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

// Unwrap returns the underlying cause.
func (e *Error) Unwrap() error { return e.Err }

// NewError builds an *Error from a catalog code and the NewProblem options.
// An unknown code cannot produce a problem: the result is an internal.error
// problem whose Err explains the bad code (never sent to clients).
func NewError(code string, opts ...ProblemOption) *Error {
	p, err := NewProblem(code, opts...)
	if err != nil {
		return &Error{Problem: internalProblem(), Err: err}
	}
	return &Error{Problem: p}
}

func internalProblem() Problem {
	p, err := NewProblem("internal.error")
	if err != nil { // catalog invariant: internal.error always exists
		panic("apicore: catalog is missing internal.error")
	}
	return p
}

type registration struct {
	target error
	code   string
}

var (
	registryMu sync.RWMutex
	registry   []registration
)

// RegisterError maps target (matched with errors.Is) to a catalog code for
// ProblemFromError. Registrations are checked in order. It panics on a nil
// target or an unknown code: both are programmer errors best caught at init.
func RegisterError(target error, code string) {
	if target == nil {
		panic("apicore: RegisterError needs a non-nil target")
	}
	if _, ok := Lookup(code); !ok {
		panic("apicore: RegisterError: unknown problem code " + code)
	}
	registryMu.Lock()
	registry = append(registry, registration{target, code})
	registryMu.Unlock()
}

// ProblemFromError maps any error to a Problem: an *Error yields its
// problem; a *CursorError its catalog problem; context.DeadlineExceeded
// dependency.timeout; a registered target its code; anything else
// internal.error. The fallback never includes err's text.
func ProblemFromError(err error) Problem {
	if err == nil {
		return internalProblem()
	}
	var ae *Error
	if errors.As(err, &ae) && ae != nil {
		return ae.Problem
	}
	var ce *CursorError
	if errors.As(err, &ce) && ce != nil {
		return ce.Problem()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		if p, perr := NewProblem("dependency.timeout"); perr == nil {
			return p
		}
	}
	registryMu.RLock()
	regs := append([]registration(nil), registry...)
	registryMu.RUnlock()
	for _, r := range regs {
		if errors.Is(err, r.target) {
			if p, perr := NewProblem(r.code); perr == nil {
				return p
			}
		}
	}
	return internalProblem()
}

// FailureFromError builds a failure envelope from err via ProblemFromError.
// WithStatus and the other envelope options apply; the default status is
// the problem's.
func FailureFromError(err error, opts ...Option) *Envelope {
	p := ProblemFromError(err)
	env, ferr := Failure("error", nil, []Problem{p}, opts...)
	if ferr != nil { // unreachable: p always has error severity
		p = internalProblem()
		env, _ = Failure("error", nil, []Problem{p}, opts...)
	}
	return &env
}

// FieldIssue builds one validation issue for the field at the RFC 6901
// pointer. code is one of the validation.* codes or conflict.duplicate.
// args.field defaults to the last pointer segment; extra args (max, min)
// come from args. Supported arg value types: string, bool, integers and
// floats; anything else is dropped. An unknown code yields validation.invalid.
func FieldIssue(pointer, code string, args map[string]any) Problem {
	out := make(map[string]Arg, len(args)+1)
	for k, v := range args {
		switch t := v.(type) {
		case string, bool, nil:
			out[k] = Arg{Raw: t}
		case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
			out[k] = Arg{Raw: t}
		case Arg:
			out[k] = t
		}
	}
	if _, ok := out["field"]; !ok {
		out["field"] = Arg{Raw: lastPointerSegment(pointer)}
	}
	p, err := NewProblem(code, WithPointer(pointer), WithArgs(out))
	if err != nil {
		p, _ = NewProblem("validation.invalid", WithPointer(pointer), WithArgs(out))
	}
	return p
}

func lastPointerSegment(ptr string) string {
	seg := ptr
	if i := strings.LastIndexByte(ptr, '/'); i >= 0 {
		seg = ptr[i+1:]
	}
	return strings.ReplaceAll(strings.ReplaceAll(seg, "~1", "/"), "~0", "~")
}
