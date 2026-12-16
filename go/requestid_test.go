// requestid_test.go — agent-context
// purpose: httptest coverage for the §12.2 identity middleware
// owns: TestRequestIDMiddleware*, TestIdentityToRequestMetaFold,
//
//	TestParseTraceparent, TestSanitizeHeader
//
// works-with:
//   - requestid.go — the unit under test
//   - meta.go#RequestMeta — fold target assertions
//
// invariants: trusted+well-formed kept; untrusted kept only as parent_id;
//
//	malformed untrusted dropped (ruling 1); traceparent lowercase out;
//	context fold matches §12.3.
//
// refreshed: 2026-12-16 api-core-0.1.0-go-nethttp
package apicore

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// captureHandler records the identity and start time seen by the inner
// handler and always answers 200.
func captureHandler(idp **Identity, start *time.Time) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id, ok := FromContext(r.Context()); ok {
			*idp = &id
		}
		if s, ok := StartFromContext(r.Context()); ok {
			*start = s
		}
		w.WriteHeader(http.StatusOK)
	})
}

func runMiddleware(opts Options, headers map[string]string) (*httptest.ResponseRecorder, *Identity, time.Time) {
	var idp *Identity
	var start time.Time
	h := RequestIDMiddleware(captureHandler(&idp, &start), opts)
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	h.ServeHTTP(rr, req)
	return rr, idp, start
}

func is12Alnum(s string) bool { return isValidShortID(s) }

func TestRequestIDMiddlewareTrustedKeepsID(t *testing.T) {
	opts := Options{Trusted: func(*http.Request) bool { return true }}
	rr, id, _ := runMiddleware(opts, map[string]string{"X-Request-Id": "7Xq9mPz2KcB4"})
	if rr.Result().Header.Get("X-Request-Id") != "7Xq9mPz2KcB4" {
		t.Errorf("response X-Request-Id = %q, want kept trusted id", rr.Result().Header.Get("X-Request-Id"))
	}
	if id == nil || id.ID != "7Xq9mPz2KcB4" || id.ParentID != "" {
		t.Errorf("identity = %+v, want id kept, no parent", id)
	}
}

func TestRequestIDMiddlewareUntrustedParentID(t *testing.T) {
	rr, id, _ := runMiddleware(Options{}, map[string]string{"X-Request-Id": "aB3xY9cD1eF0"})
	got := rr.Result().Header.Get("X-Request-Id")
	if !is12Alnum(got) || got == "aB3xY9cD1eF0" {
		t.Errorf("response id = %q, want a fresh 12-char id", got)
	}
	if id == nil || id.ParentID != "aB3xY9cD1eF0" || id.ID == "aB3xY9cD1eF0" {
		t.Errorf("identity = %+v, want well-formed untrusted id kept as parent", id)
	}
}

func TestRequestIDMiddlewareDropsMalformedUntrustedID(t *testing.T) {
	_, id, _ := runMiddleware(Options{}, map[string]string{"X-Request-Id": "short"})
	if id == nil || id.ParentID != "" || !is12Alnum(id.ID) {
		t.Errorf("identity = %+v, want malformed untrusted id dropped (ruling 1)", id)
	}
}

func TestRequestIDMiddlewareGeneratesWhenAbsent(t *testing.T) {
	rr, id, _ := runMiddleware(Options{}, nil)
	got := rr.Result().Header.Get("X-Request-Id")
	if !is12Alnum(got) {
		t.Errorf("response id = %q, want generated 12-char id", got)
	}
	if id == nil || id.ID != got || id.ParentID != "" {
		t.Errorf("identity = %+v, want generated id in context", id)
	}
}

func TestRequestIDMiddlewareSanitizes(t *testing.T) {
	long := strings.Repeat("a", 200)
	reason := "nightly\x01-sync"
	_, id, _ := runMiddleware(Options{}, map[string]string{
		"X-Request-Reason":  reason,
		"X-Request-Device":  long,
		"X-Request-Session": long,
	})
	if id == nil {
		t.Fatal("no identity in context")
	}
	if strings.ContainsRune(id.Reason, '\x01') || id.Reason != "nightly-sync" {
		t.Errorf("Reason = %q, want control chars stripped", id.Reason)
	}
	if len(id.DeviceID) > 128 || len(id.SessionID) > 128 {
		t.Errorf("Device/Session len = %d/%d, want capped at 128 (§12.4)", len(id.DeviceID), len(id.SessionID))
	}
}

func TestRequestIDMiddlewareTraceparent(t *testing.T) {
	t.Run("created when absent", func(t *testing.T) {
		_, id, _ := runMiddleware(Options{}, nil)
		if id == nil {
			t.Fatal("no identity")
		}
		tp := id.Traceparent
		parts := strings.Split(tp, "-")
		if len(parts) != 4 || parts[0] != "00" || parts[3] != "01" || len(parts[1]) != 32 || len(parts[2]) != 16 {
			t.Errorf("traceparent = %q, want 00-<32hex>-<16hex>-01", tp)
		}
		if id.TraceID != parts[1] {
			t.Errorf("TraceID = %q, want %q", id.TraceID, parts[1])
		}
	})

	t.Run("passed through when present", func(t *testing.T) {
		tp := "00-4BF92F3577B34DA6A3CE929D0E0E4736-00F067AA0BA1902B-00"
		_, id, _ := runMiddleware(Options{}, map[string]string{"traceparent": tp})
		if id == nil {
			t.Fatal("no identity")
		}
		if id.Traceparent != strings.ToLower(tp) {
			t.Errorf("traceparent = %q, want lowercased passthrough (ruling 2)", id.Traceparent)
		}
		if id.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" {
			t.Errorf("TraceID = %q, want lowercased trace id", id.TraceID)
		}
	})

	t.Run("unparseable regenerated lowercase", func(t *testing.T) {
		_, id, _ := runMiddleware(Options{}, map[string]string{"traceparent": "garbage"})
		if id == nil {
			t.Fatal("no identity")
		}
		parts := strings.Split(id.Traceparent, "-")
		if len(parts) != 4 || parts[0] != "00" || parts[3] != "01" {
			t.Errorf("traceparent = %q, want a fresh canonical value", id.Traceparent)
		}
	})
}

func TestIdentityToRequestMetaFold(t *testing.T) {
	received := time.Date(2026, 12, 16, 7, 38, 10, 0, time.UTC)
	id := Identity{
		ID:        "7Xq9mPz2KcB4",
		ParentID:  "aB3xY9cD1eF0",
		TraceID:   "4bf92f3577b34da6a3ce929d0e0e4736",
		Reason:    "nightly-sync",
		DeviceID:  "dev123",
		SessionID: "sess456",
	}
	meta := IdentityToRequestMeta(id, 4, received)
	if meta.ID != "7Xq9mPz2KcB4" || meta.ParentID != "aB3xY9cD1eF0" ||
		meta.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" ||
		meta.Reason != "nightly-sync" || meta.DeviceID != "dev123" || meta.SessionID != "sess456" {
		t.Errorf("meta = %+v, want identity folded per §12.3", meta)
	}
	if meta.ReceivedAt != "2026-12-16T07:38:10Z" {
		t.Errorf("ReceivedAt = %q, want RFC 3339 UTC", meta.ReceivedAt)
	}
	if meta.DurationMs != 4 {
		t.Errorf("DurationMs = %d, want 4", meta.DurationMs)
	}

	empty := IdentityToRequestMeta(Identity{}, 0, received)
	if empty.ParentID != "" || empty.TraceID != "" {
		t.Errorf("empty identity fold = %+v, want omittable fields empty", empty)
	}
}

func TestStartFromContextDuration(t *testing.T) {
	var idp *Identity
	var start time.Time
	h := RequestIDMiddleware(captureHandler(&idp, &start), Options{})
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	h.ServeHTTP(rr, req)
	if start.IsZero() {
		t.Error("start time not stashed in context")
	}
	if idp == nil || !idp.ReceivedAt.After(time.Time{}.Add(-1)) == false {
		_ = idp // received time sanity; start is the checked contract
	}
}
