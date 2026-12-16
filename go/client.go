// client.go — agent-context
// purpose: §2 (contract 0.3) log attrs, outbound propagation, typed decoding
// owns: LogAttrs, NewTransport, Typed, TypedBatchItem, Decode, DecodeResponse
// works-with:
//   - requestid.go#FromContext — the identity stashed by RequestIDMiddleware
//   - envelope.go#Envelope — Typed[T] mirrors it with Data T
//
// invariants: NewTransport clones before mutating and never overwrites a
//
//	caller-set header; forwards only X-Request-Id and traceparent;
//	DecodeResponse maps application/problem+json to a failure Typed[T]
//
// refreshed: 2026-12-17 api-core-0.3.0-go
package apicore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"
)

// LogAttrs returns slog attributes for the request identity in ctx:
// request_id, parent_id when set, and trace_id. It returns nil when ctx
// carries no identity.
func LogAttrs(ctx context.Context) []slog.Attr {
	id, ok := FromContext(ctx)
	if !ok {
		return nil
	}
	attrs := []slog.Attr{slog.String("request_id", id.ID)}
	if id.ParentID != "" {
		attrs = append(attrs, slog.String("parent_id", id.ParentID))
	}
	return append(attrs, slog.String("trace_id", id.TraceID))
}

type propagatingTransport struct{ base http.RoundTripper }

// NewTransport wraps base (nil means http.DefaultTransport) so every
// outbound request made with a context that carries a request identity gets
// X-Request-Id and a traceparent (same trace id, new span id, same flags).
// Headers the caller already set are never overwritten.
func NewTransport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &propagatingTransport{base: base}
}

func (t *propagatingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	id, ok := FromContext(req.Context())
	if !ok {
		return t.base.RoundTrip(req)
	}
	needID := id.ID != "" && req.Header.Get("X-Request-Id") == ""
	traceparent := ""
	if id.TraceID != "" && req.Header.Get("traceparent") == "" {
		traceparent = outboundTraceparent(id)
	}
	if !needID && traceparent == "" {
		return t.base.RoundTrip(req)
	}
	req = req.Clone(req.Context())
	if needID {
		req.Header.Set("X-Request-Id", id.ID)
	}
	if traceparent != "" {
		req.Header.Set("traceparent", traceparent)
	}
	return t.base.RoundTrip(req)
}

func outboundTraceparent(id Identity) string {
	flags := "01"
	if parts := strings.Split(id.Traceparent, "-"); len(parts) == 4 {
		flags = parts[3]
	}
	span := make([]byte, 8)
	for {
		if _, err := rand.Read(span); err != nil {
			span = []byte{0, 0, 0, 0, 0, 0, 0, 1}
		}
		if hex.EncodeToString(span) != "0000000000000000" {
			break
		}
	}
	return "00-" + id.TraceID + "-" + hex.EncodeToString(span) + "-" + flags
}

// Typed is Envelope with a typed Data field. Same JSON.
type Typed[T any] struct {
	Outcome    Outcome   `json:"outcome" swaggertype:"string" enums:"success,partial,failure" example:"success"`
	Status     int       `json:"status" example:"200"`
	Kind       string    `json:"kind" example:"user"`
	Data       T         `json:"data" extensions:"x-nullable"`
	Pagination *Page     `json:"pagination" extensions:"x-nullable"`
	Issues     []Problem `json:"issues"`
	Meta       Meta      `json:"meta"`
}

// TypedBatchItem is BatchItem with a typed Data field. Use it as the
// element type of T when decoding a batch envelope: Typed[[]TypedBatchItem[U]].
type TypedBatchItem[T any] struct {
	Index   int       `json:"index" example:"0"`
	Outcome Outcome   `json:"outcome" swaggertype:"string" enums:"success,partial,failure" example:"success"`
	Status  int       `json:"status" example:"200"`
	Data    T         `json:"data" extensions:"x-nullable"`
	Issues  []Problem `json:"issues"`
}

// Decode reads one JSON envelope from r into a Typed[T]. A document with no
// outcome is not an envelope and returns an error.
func Decode[T any](r io.Reader) (*Typed[T], error) {
	var t Typed[T]
	if err := json.NewDecoder(r).Decode(&t); err != nil {
		return nil, fmt.Errorf("apicore: decode envelope: %w", err)
	}
	if t.Outcome == "" {
		return nil, fmt.Errorf("apicore: decode envelope: document has no outcome")
	}
	if t.Issues == nil {
		t.Issues = []Problem{}
	}
	return &t, nil
}

// DecodeResponse decodes resp.Body. For Content-Type application/problem+json
// it returns a failure-shaped Typed[T]: outcome failure, status the
// problem's (else the HTTP status), issues = [problem], zero Data. The
// caller still owns and closes resp.Body.
func DecodeResponse[T any](resp *http.Response) (*Typed[T], error) {
	if resp == nil || resp.Body == nil {
		return nil, fmt.Errorf("apicore: decode response: nil response or body")
	}
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mt != "application/problem+json" {
		return Decode[T](resp.Body)
	}
	var p Problem
	if err := json.NewDecoder(resp.Body).Decode(&p); err != nil {
		return nil, fmt.Errorf("apicore: decode problem: %w", err)
	}
	if p.Args == nil {
		p.Args = map[string]Arg{}
	}
	if p.Severity == "" {
		p.Severity = SeverityError
	}
	status := p.Status
	if status == 0 {
		status = resp.StatusCode
		p.Status = status
	}
	reqID := resp.Header.Get("X-Request-Id")
	if p.RequestID != nil && *p.RequestID != "" {
		reqID = *p.RequestID
	}
	locale := resp.Header.Get("Content-Language")
	if locale == "" {
		locale = "en"
	}
	var zero T
	return &Typed[T]{
		Outcome: OutcomeFailure,
		Status:  status,
		Kind:    "error",
		Data:    zero,
		Issues:  []Problem{p},
		Meta: Meta{
			Request: RequestMeta{ID: reqID, ReceivedAt: time.Now().UTC().Format(time.RFC3339)},
			Locale:  locale,
		},
	}, nil
}
