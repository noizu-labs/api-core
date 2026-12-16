package apicore

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func identityCtx() context.Context {
	var got context.Context
	h := RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Context() }))
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("traceparent", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-00")
	r.Header.Set("X-Request-Id", "AbCdEfGh1234")
	h.ServeHTTP(httptest.NewRecorder(), r)
	return got
}

func TestLogAttrs(t *testing.T) {
	if LogAttrs(context.Background()) != nil {
		t.Error("no identity should give nil")
	}
	attrs := LogAttrs(identityCtx())
	keys := []string{}
	for _, a := range attrs {
		keys = append(keys, a.Key)
	}
	if strings.Join(keys, ",") != "request_id,parent_id,trace_id" {
		t.Errorf("keys %v", keys)
	}
}

func TestNewTransportPropagates(t *testing.T) {
	var seen http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
	}))
	defer srv.Close()
	ctx := identityCtx()
	id, _ := FromContext(ctx)
	c := &http.Client{Transport: NewTransport(nil)}

	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
	req.Header.Set("Authorization", "secret")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if seen.Get("X-Request-Id") != id.ID {
		t.Errorf("request id %q want %q", seen.Get("X-Request-Id"), id.ID)
	}
	tp := seen.Get("traceparent")
	if !regexp.MustCompile(`^00-0af7651916cd43dd8448eb211c80319c-[0-9a-f]{16}-00$`).MatchString(tp) || strings.Contains(tp, "b7ad6b7169203331") {
		t.Errorf("traceparent %q: want same trace, new span, same flags", tp)
	}
	if req.Header.Get("X-Request-Id") != "" || req.Header.Get("traceparent") != "" {
		t.Error("caller's request was mutated")
	}
	if seen.Get("Authorization") != "secret" {
		t.Error("caller header lost")
	}
}

func TestNewTransportKeepsCallerHeaders(t *testing.T) {
	var seen http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = r.Header.Clone() }))
	defer srv.Close()
	req, _ := http.NewRequestWithContext(identityCtx(), "GET", srv.URL, nil)
	req.Header.Set("X-Request-Id", "mine")
	req.Header.Set("traceparent", "00-11111111111111111111111111111111-2222222222222222-01")
	resp, err := (&http.Client{Transport: NewTransport(nil)}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if seen.Get("X-Request-Id") != "mine" || seen.Get("traceparent") != "00-11111111111111111111111111111111-2222222222222222-01" {
		t.Errorf("caller headers overwritten: %v", seen)
	}
}

func TestNewTransportNoIdentityPassesThrough(t *testing.T) {
	var seen http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = r.Header.Clone() }))
	defer srv.Close()
	resp, err := (&http.Client{Transport: NewTransport(http.DefaultTransport)}).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if seen.Get("X-Request-Id") != "" || seen.Get("traceparent") != "" {
		t.Errorf("headers added without identity: %v", seen)
	}
}

type user struct {
	ID string `json:"id"`
}

func TestDecodeTyped(t *testing.T) {
	body := `{"outcome":"success","status":200,"kind":"user","data":{"id":"u1"},"pagination":null,"issues":[],"meta":{"request":{"id":"x","received_at":"t","duration_ms":1},"cache":null,"api_version":"v","locale":"en"}}`
	got, err := Decode[user](strings.NewReader(body))
	if err != nil || got.Data.ID != "u1" || got.Outcome != OutcomeSuccess {
		t.Fatalf("%+v %v", got, err)
	}
	batch := `{"outcome":"partial","status":200,"kind":"batch<user>","data":[{"index":0,"outcome":"success","status":201,"data":{"id":"u1"},"issues":[]}],"pagination":null,"issues":[],"meta":{"request":{"id":"x","received_at":"t","duration_ms":1},"cache":null,"api_version":"v","locale":"en"}}`
	b, err := Decode[[]TypedBatchItem[user]](strings.NewReader(batch))
	if err != nil || b.Data[0].Data.ID != "u1" || b.Data[0].Status != 201 {
		t.Fatalf("%+v %v", b, err)
	}
	if _, err := Decode[user](strings.NewReader(`{"data":1}`)); err == nil {
		t.Error("non-envelope accepted")
	}
	if _, err := Decode[user](strings.NewReader(`{`)); err == nil {
		t.Error("bad JSON accepted")
	}
}

func TestDecodeResponseProblemJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "application/problem+json; charset=utf-8")
	rec.Header().Set("X-Request-Id", "hdrid")
	rec.WriteString(`{"type":"not_found.resource","code":"not_found.resource","category":"not_found","severity":"error","status":404,"title":"Not found","message":"gone","args":{},"retryable":false,"detail":"gone","request_id":"bodyid"}`)
	got, err := DecodeResponse[user](rec.Result())
	if err != nil {
		t.Fatal(err)
	}
	if got.Outcome != OutcomeFailure || got.Status != 404 || len(got.Issues) != 1 || got.Issues[0].Code != "not_found.resource" || got.Data != (user{}) {
		t.Errorf("%+v", got)
	}
	if got.Meta.Request.ID != "bodyid" || got.Kind != "error" {
		t.Errorf("meta/kind: %+v", got.Meta)
	}
}

func TestDecodeResponseEnvelope(t *testing.T) {
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "application/json")
	rec.WriteString(`{"outcome":"success","status":200,"kind":"user","data":{"id":"u9"},"pagination":null,"issues":[],"meta":{"request":{"id":"x","received_at":"t","duration_ms":1},"cache":null,"api_version":"v","locale":"en"}}`)
	resp := rec.Result()
	got, err := DecodeResponse[user](resp)
	if err != nil || got.Data.ID != "u9" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := DecodeResponse[user](&http.Response{}); err == nil {
		t.Error("nil body accepted")
	}
	_, _ = io.Copy(io.Discard, resp.Body)
}
