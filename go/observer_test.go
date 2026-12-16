package apicore

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

type recObserver struct {
	mu     sync.Mutex
	starts []RequestEvent
	stops  []ResponseEvent
	panics bool
}

func (o *recObserver) RequestStart(_ context.Context, e RequestEvent) {
	o.mu.Lock()
	o.starts = append(o.starts, e)
	o.mu.Unlock()
	if o.panics {
		panic("start boom")
	}
}

func (o *recObserver) RequestStop(_ context.Context, e ResponseEvent) {
	o.mu.Lock()
	o.stops = append(o.stops, e)
	o.mu.Unlock()
	if o.panics {
		panic("stop boom")
	}
}

func failureEnv(t *testing.T, r *http.Request) *Envelope {
	t.Helper()
	p, _ := NewProblem("not_found.resource")
	env, err := Failure("error", nil, []Problem{p}, WithMeta(MetaFromRequest(r, "v1")))
	if err != nil {
		t.Fatal(err)
	}
	return &env
}

func TestObserverStartStopOnce(t *testing.T) {
	obs := &recObserver{}
	h := RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env := failureEnv(t, r)
		if err := Respond(w, r, env); err != nil {
			t.Error(err)
		}
		// A second write must not fire stop again.
		_ = WriteEnvelope(httptest.NewRecorder(), r, env)
	}), Options{Observer: obs})
	r := httptest.NewRequest("GET", "/users/9?x=1", nil)
	r.Header.Set("X-Request-Id", "AbCdEfGh1234")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)

	if len(obs.starts) != 1 || len(obs.stops) != 1 {
		t.Fatalf("starts=%d stops=%d", len(obs.starts), len(obs.stops))
	}
	s, e := obs.starts[0], obs.stops[0]
	if s.Method != "GET" || s.Path != "/users/9" || s.ParentID != "AbCdEfGh1234" || len(s.RequestID) != 12 || s.TraceID == "" || s.ReceivedAt.IsZero() {
		t.Errorf("start %+v", s)
	}
	if e.RequestEvent != s || e.Status != 404 || e.Outcome != OutcomeFailure || e.Kind != "error" || e.DurationMs < 0 ||
		!reflect.DeepEqual(e.Codes, []string{"not_found.resource"}) {
		t.Errorf("stop %+v", e)
	}
	if rec.Code != 404 {
		t.Errorf("response status %d", rec.Code)
	}
}

func TestObserverProblemJSONAndNotModified(t *testing.T) {
	obs := &recObserver{}
	h := RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/nm" {
			WriteNotModified(w, r, "1")
			return
		}
		_ = Respond(w, r, failureEnv(t, r))
	}), Options{Observer: obs})
	r := httptest.NewRequest("GET", "/p", nil)
	r.Header.Set("Accept", "application/problem+json")
	h.ServeHTTP(httptest.NewRecorder(), r)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/nm", nil))
	if len(obs.starts) != 2 || len(obs.stops) != 2 || obs.stops[0].Status != 404 || obs.stops[1].Status != 304 {
		t.Errorf("starts=%d stops=%+v", len(obs.starts), obs.stops)
	}
}

func TestObserverPanicRecovered(t *testing.T) {
	obs := &recObserver{panics: true}
	h := RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := Respond(w, r, failureEnv(t, r)); err != nil {
			t.Error(err)
		}
	}), Options{Observer: obs})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), `"not_found.resource"`) {
		t.Errorf("response broken: %d %s", rec.Code, rec.Body.String())
	}
	if len(obs.starts) != 1 || len(obs.stops) != 1 {
		t.Errorf("starts=%d stops=%d", len(obs.starts), len(obs.stops))
	}
}

func TestNoObserverStillWorks(t *testing.T) {
	h := RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = Respond(w, r, failureEnv(t, r))
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 404 {
		t.Errorf("status %d", rec.Code)
	}
}

func TestSlogObserver(t *testing.T) {
	var buf bytes.Buffer
	l := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h := RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = Respond(w, r, failureEnv(t, r))
	}), Options{Observer: SlogObserver(l)})
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/z", nil))
	out := buf.String()
	for _, want := range []string{"request start", "request stop", "status=404", "outcome=failure", "path=/z", "not_found.resource"} {
		if !strings.Contains(out, want) {
			t.Errorf("log missing %q:\n%s", want, out)
		}
	}
}

func TestRenderLinkAndCDNHeaders(t *testing.T) {
	next, prev := "c1.n", "c1.p"
	env, err := List([]any{}, &Page{Limit: 3, HasNext: true, HasPrev: true, Next: &next, Prev: &prev, Self: "c1.s"},
		WithKind("user"), WithMeta(MetaFromRequest(nil, "v1")))
	if err != nil {
		t.Fatal(err)
	}
	vt := []string{"user:42@v17", "org:7@v3", "user:42@v18"}

	r := httptest.NewRequest("GET", "/users?status=a&after=old", nil)
	rec := httptest.NewRecorder()
	if err := Respond(rec, r, &env, WithLinkHeader(""), WithSurrogateKeys(vt)); err != nil {
		t.Fatal(err)
	}
	if got := rec.Header().Get("Link"); got != `</users?status=a&after=c1.n&limit=3>; rel="next", </users?status=a&before=c1.p&limit=3>; rel="prev"` {
		t.Errorf("Link %q", got)
	}
	if got := rec.Header().Get("Surrogate-Key"); got != "org:7 user:42" {
		t.Errorf("Surrogate-Key %q", got)
	}
	if rec.Header().Get("Cache-Tag") != "" {
		t.Error("Cache-Tag set unexpectedly")
	}

	rec = httptest.NewRecorder()
	_ = WriteEnvelope(rec, r, &env, WithCacheTag(vt), WithLinkHeader("https://api.test/users"))
	if got := rec.Header().Get("Cache-Tag"); got != "org:7,user:42" {
		t.Errorf("Cache-Tag %q", got)
	}
	if !strings.HasPrefix(rec.Header().Get("Link"), `<https://api.test/users?after=c1.n&limit=3>`) {
		t.Errorf("Link %q", rec.Header().Get("Link"))
	}

	rec = httptest.NewRecorder()
	_ = WriteEnvelope(rec, r, &env)
	if rec.Header().Get("Link") != "" || rec.Header().Get("Surrogate-Key") != "" {
		t.Error("headers emitted without options")
	}
}
