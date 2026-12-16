// observer.go — agent-context
// purpose: §5 (contract 0.3) request start/stop observer hooks
// owns: Observer, RequestEvent, ResponseEvent, SlogObserver, observation plumbing
// works-with:
//   - requestid.go#RequestIDMiddleware — fires start, stashes the observation
//   - render.go#WriteEnvelope — fires stop (via Respond/NegotiateProblem too)
//
// invariants: stop fires at most once per request; observer panics are
//
//	recovered and never break the response
//
// refreshed: 2026-12-17 api-core-0.3.0-go
package apicore

import (
	"context"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"
)

// RequestEvent is the request-start event. ParentID is "" when unset.
type RequestEvent struct {
	RequestID  string
	ParentID   string
	TraceID    string
	Method     string
	Path       string
	ReceivedAt time.Time
}

// ResponseEvent is the request-stop event: the start fields plus the result.
type ResponseEvent struct {
	RequestEvent
	Status     int
	Outcome    Outcome
	Kind       string
	DurationMs int64
	// Codes are the issue codes in order.
	Codes []string
}

// Observer receives request lifecycle events. Implementations must be safe
// for concurrent use. A panic is recovered and ignored.
type Observer interface {
	RequestStart(ctx context.Context, e RequestEvent)
	RequestStop(ctx context.Context, e ResponseEvent)
}

type observeKey struct{}

type observation struct {
	obs     Observer
	start   RequestEvent
	stopped atomic.Bool
}

func (o *observation) fireStart(ctx context.Context) {
	defer func() { _ = recover() }()
	o.obs.RequestStart(ctx, o.start)
}

// stop fires RequestStop once.
func (o *observation) stop(ctx context.Context, status int, outcome Outcome, kind string, codes []string) {
	if !o.stopped.CompareAndSwap(false, true) {
		return
	}
	defer func() { _ = recover() }()
	if codes == nil {
		codes = []string{}
	}
	o.obs.RequestStop(ctx, ResponseEvent{
		RequestEvent: o.start,
		Status:       status,
		Outcome:      outcome,
		Kind:         kind,
		DurationMs:   time.Since(o.start.ReceivedAt).Milliseconds(),
		Codes:        codes,
	})
}

func observationFrom(ctx context.Context) *observation {
	o, _ := ctx.Value(observeKey{}).(*observation)
	return o
}

// stopForEnvelope fires stop for env on the request's observation, if any.
func stopForEnvelope(r *http.Request, env *Envelope) {
	if r == nil {
		return
	}
	ctx := r.Context()
	o := observationFrom(ctx)
	if o == nil {
		return
	}
	codes := make([]string, 0, len(env.Issues))
	for _, p := range env.Issues {
		codes = append(codes, p.Code)
	}
	o.stop(ctx, env.Status, env.Outcome, env.Kind, codes)
}

// SlogObserver logs start at debug level and stop at info level (warn for
// 5xx), with the request identity attributes.
func SlogObserver(l *slog.Logger) Observer {
	if l == nil {
		l = slog.Default()
	}
	return &slogObserver{l: l}
}

type slogObserver struct{ l *slog.Logger }

func (s *slogObserver) base(e RequestEvent) []slog.Attr {
	a := []slog.Attr{slog.String("request_id", e.RequestID)}
	if e.ParentID != "" {
		a = append(a, slog.String("parent_id", e.ParentID))
	}
	return append(a, slog.String("trace_id", e.TraceID), slog.String("method", e.Method), slog.String("path", e.Path))
}

func (s *slogObserver) RequestStart(ctx context.Context, e RequestEvent) {
	s.l.LogAttrs(ctx, slog.LevelDebug, "request start", s.base(e)...)
}

func (s *slogObserver) RequestStop(ctx context.Context, e ResponseEvent) {
	a := append(s.base(e.RequestEvent),
		slog.Int("status", e.Status),
		slog.String("outcome", string(e.Outcome)),
		slog.String("kind", e.Kind),
		slog.Int64("duration_ms", e.DurationMs),
		slog.Any("codes", e.Codes))
	level := slog.LevelInfo
	if e.Status >= 500 {
		level = slog.LevelWarn
	}
	s.l.LogAttrs(ctx, level, "request stop", a...)
}
