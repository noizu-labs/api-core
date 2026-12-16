// requestid.go — agent-context
// purpose: §12.2 edge middleware — request identity, traceparent, sanitization
// owns: RequestIDMiddleware, Identity, Options, IdentityToRequestMeta,
//
//	FromContext, StartFromContext, parseTraceparent/makeTraceparent,
//	newRequestID62 (12-char base62), sanitize helpers
//
// works-with:
//   - meta.go#RequestMeta — the handler-side fold target
//   - net/http — header read/write, context stash, response header
//
// invariants: id is the authority for the CURRENT request (§12.4);
//
//	untrusted caller IDs never become the id — recorded as parent_id
//	(§12.2 step 3); reason/device/session stripped of control chars and
//	capped at 128; traceparent regenerated when unparseable
//
// refreshed: 2026-12-16 api-core-0.1.0-go-nethttp
package apicore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"math/big"
	"net/http"
	"strings"
	"time"
)

// identityKey and startKey are the context keys for the middleware stash.
type identityKey struct{}
type startKey struct{}

// Identity is the request identity the edge middleware derives per
// SPEC.md section 12.2. ParentID is set only for an untrusted caller's
// supplied ID; ID is always the generated or trusted-kept ID — the
// authority for the current request (section 12.4).
type Identity struct {
	ID          string
	ParentID    string
	TraceID     string
	Traceparent string
	Reason      string
	DeviceID    string
	SessionID   string
	// ReceivedAt is when the edge received the request (§12.3); it is
	// both the meta.received_at source and the duration_ms start time.
	ReceivedAt time.Time
}

// Options configures the middleware. Trusted reports whether the caller
// is trusted; nil means untrusted for every request.
type Options struct {
	Trusted func(*http.Request) bool
	// Observer, when set, receives request start (from this middleware)
	// and stop (from WriteEnvelope / Respond) events. See observer.go.
	Observer Observer
}

// RequestIDMiddleware wraps next in the section 12.2 edge procedure and
// returns the resulting http.Handler.
func RequestIDMiddleware(next http.Handler, opts ...Options) http.Handler {
	cfg := Options{}
	for _, o := range opts {
		cfg = o
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := deriveIdentity(r, cfg)
		r = id.apply(r)
		w.Header().Set("X-Request-Id", id.ID)
		r = r.WithContext(context.WithValue(r.Context(), startKey{}, id.ReceivedAt))
		if cfg.Observer != nil {
			obs := &observation{obs: cfg.Observer, start: RequestEvent{
				RequestID: id.ID, ParentID: id.ParentID, TraceID: id.TraceID,
				Method: r.Method, Path: r.URL.Path, ReceivedAt: id.ReceivedAt,
			}}
			r = r.WithContext(context.WithValue(r.Context(), observeKey{}, obs))
			obs.fireStart(r.Context())
		}
		next.ServeHTTP(w, r)
	})
}

// deriveIdentity implements SPEC.md section 12.2 steps 1-6.
func deriveIdentity(r *http.Request, cfg Options) *Identity {
	receivedAt := time.Now().UTC()
	id := &Identity{ReceivedAt: receivedAt}
	raw := r.Header.Get("X-Request-Id")

	switch {
	case cfg.Trusted != nil && cfg.Trusted(r) && isValidShortID(raw):
		// Step 2: trusted caller with a well-formed ID keeps it.
		id.ID = raw
	default:
		// Steps 3-4 with footnote 2's format validation: a well-formed
		// untrusted ID is kept as parent_id; a malformed one is dropped
		// entirely (never written to logs) and only the fresh ID is used.
		if isValidShortID(raw) {
			id.ParentID = raw
		}
		id.ID = newRequestID62()
	}

	// Step 5: read or create traceparent.
	tp := r.Header.Get("traceparent")
	if parsed, ok := parseTraceparent(tp); ok {
		id.Traceparent = parsed
		id.TraceID = traceIDOf(parsed)
	} else {
		id.Traceparent = makeTraceparent()
		id.TraceID = traceIDOf(id.Traceparent)
	}

	// Section 12.4 sanitization for the optional headers.
	id.Reason = sanitizeHeader(r.Header.Get("X-Request-Reason"))
	id.DeviceID = sanitizeHeader(r.Header.Get("X-Request-Device"))
	id.SessionID = sanitizeHeader(r.Header.Get("X-Request-Session"))
	return id
}

// apply returns the request with identity headers forwarded downstream:
// X-Request-Id is the fresh authority ID and traceparent is the parsed or
// created value (section 12.2 step 6).
func (id *Identity) apply(r *http.Request) *http.Request {
	ctx := context.WithValue(r.Context(), identityKey{}, id)
	r2 := r.Clone(ctx)
	r2.Header.Set("X-Request-Id", id.ID)
	r2.Header.Set("traceparent", id.Traceparent)
	return r2
}

// FromContext returns the request identity and whether it was stashed.
func FromContext(ctx context.Context) (Identity, bool) {
	if id, ok := ctx.Value(identityKey{}).(*Identity); ok && id != nil {
		return *id, true
	}
	return Identity{}, false
}

// StartFromContext returns the request start time the middleware stashed.
func StartFromContext(ctx context.Context) (time.Time, bool) {
	if t, ok := ctx.Value(startKey{}).(time.Time); ok {
		return t, true
	}
	return time.Time{}, false
}

// IdentityToRequestMeta folds the identity into the core RequestMeta
// (SPEC.md section 12.3): id, parent_id when set, trace_id, the sanitized
// reason/device/session, received_at RFC 3339 UTC and duration_ms.
func IdentityToRequestMeta(id Identity, durationMs int64, receivedAt time.Time) RequestMeta {
	return RequestMeta{
		ID:         id.ID,
		ParentID:   id.ParentID,
		TraceID:    id.TraceID,
		Reason:     id.Reason,
		DeviceID:   id.DeviceID,
		SessionID:  id.SessionID,
		ReceivedAt: receivedAt.UTC().Format(time.RFC3339),
		DurationMs: int(durationMs),
	}
}

// isValidShortID reports whether s matches the short-UUID format: 12
// characters of [A-Za-z0-9] (SPEC.md section 12.1).
func isValidShortID(s string) bool {
	if len(s) != 12 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') {
			return false
		}
	}
	return true
}

// newRequestID62 generates a 12-character base62 ID via crypto/rand.
func newRequestID62() string {
	const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	out := make([]byte, 12)
	for i := range out {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			// crypto/rand failure: deterministic fallback keeps the
			// format valid (see build.go newRequestID's fallback).
			out[i] = '0'
			continue
		}
		out[i] = alphabet[n.Int64()]
	}
	return string(out)
}

// makeTraceparent creates 00-<32hex>-<16hex>-01 per W3C Trace Context.
func makeTraceparent() string {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		buf = make([]byte, 24)
		for i := range buf {
			buf[i] = 0
		}
	}
	return "00-" + hex.EncodeToString(buf[:16]) + "-" + hex.EncodeToString(buf[16:]) + "-01"
}

// parseTraceparent validates and returns the canonical form of a
// traceparent value (version-traceid-spanid-flags; traceid 32 hex,
// spanid 16 hex). It returns ok=false for anything unparseable.
func parseTraceparent(v string) (string, bool) {
	parts := strings.Split(v, "-")
	if len(parts) != 4 {
		return "", false
	}
	if !isHex(parts[0], 2) || !isHex(parts[1], 32) || !isHex(parts[2], 16) || !isHex(parts[3], 2) {
		return "", false
	}
	if parts[0] == "ff" {
		return "", false
	}
	return strings.ToLower(v), true
}

// traceIDOf extracts the trace id from a canonical traceparent.
func traceIDOf(tp string) string {
	parts := strings.Split(tp, "-")
	if len(parts) != 4 {
		return ""
	}
	return parts[1]
}

// isHex reports whether s is exactly n lowercase/uppercase hex chars.
func isHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// sanitizeHeader strips control characters and caps the value at 128
// characters (SPEC.md section 12.4).
func sanitizeHeader(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	out := b.String()
	if len(out) > 128 {
		out = out[:128]
	}
	return out
}
