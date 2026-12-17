// Command demo-go serves the shared api-core demo "user" API (see ../README.md).
package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"log"
	"math/big"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/noizu-labs-fragmented-keys/fragmented-keys-go/djangoredis"
	"github.com/noizu-labs-fragmented-keys/fragmented-keys-go/fragkeys"
	apicore "github.com/noizu-labs/api-core/go"
	fkstore "github.com/noizu-labs/api-core/go/fragkeys"
	"github.com/redis/go-redis/v9"
)

const apiVersion = "2026-12-01"

type user struct {
	ID, Name, Email string
	Version         string
}

func (u user) resource() map[string]any {
	return map[string]any{
		"kind": "user", "ref": "ref.user." + u.ID, "version": u.Version,
		"id": u.ID, "name": u.Name, "email": u.Email,
	}
}

type store struct {
	mu    sync.Mutex
	users []user
}

func newStore() *store {
	return &store{users: []user{
		{"u_8Hk2pQ1x", "Ada", "ada@example.com", "1"},
		{"u_3Lm9zR2y", "Grace", "grace@example.com", "1"},
	}}
}

func (s *store) emailTaken(email string) bool {
	for _, u := range s.users {
		if strings.EqualFold(u.Email, email) {
			return true
		}
	}
	return false
}

func newID() string {
	const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	b := make([]byte, 8)
	for i := range b {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		b[i] = alphabet[n.Int64()]
	}
	return "u_" + string(b)
}

func metaFor(r *http.Request) apicore.Meta { return apicore.MetaFromRequest(r, apiVersion) }

func send(w http.ResponseWriter, r *http.Request, env apicore.Envelope, err error, opts ...apicore.WriteOption) {
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := apicore.Respond(w, r, &env, opts...); err != nil {
		log.Printf("respond: %v", err)
	}
}

func problem(code string, opts ...apicore.ProblemOption) apicore.Problem {
	p, err := apicore.NewProblem(code, opts...)
	if err != nil {
		log.Fatalf("catalog: %v", err)
	}
	return p
}

func fail(w http.ResponseWriter, r *http.Request, issues ...apicore.Problem) {
	env, err := apicore.Failure("error", nil, issues, apicore.WithMeta(metaFor(r)))
	send(w, r, env, err)
}

func failWith(w http.ResponseWriter, r *http.Request, issue apicore.Problem, opts ...apicore.WriteOption) {
	env, err := apicore.Failure("error", nil, []apicore.Problem{issue}, apicore.WithMeta(metaFor(r)))
	send(w, r, env, err, opts...)
}

func strArg(s string) apicore.Arg { return apicore.Arg{Raw: s} }

type server struct{ st *store }

func (s *server) notFound(w http.ResponseWriter, r *http.Request) {
	fail(w, r, problem("not_found.resource", apicore.WithMessage("resource not found")))
}

func methodNotAllowed(w http.ResponseWriter, r *http.Request, allow ...string) {
	failWith(w, r, problem("request.method_not_allowed", apicore.WithMessage("method "+r.Method+" not allowed")), apicore.WithAllow(allow...))
}

func malformed(w http.ResponseWriter, r *http.Request, msg string, opts ...apicore.ProblemOption) {
	fail(w, r, problem("request.malformed", append([]apicore.ProblemOption{apicore.WithMessage(msg)}, opts...)...))
}

// ---- cursors ----

// devCursorKey is the fixed fallback signing key (32+ bytes) used when
// API_CORE_DEMO_CURSOR_KEY is unset. Demo only.
const devCursorKey = "api-core-demo-dev-cursor-key-0123456789"

var codec = mustCodec()

func mustCodec() *apicore.CursorCodec {
	key := os.Getenv("API_CORE_DEMO_CURSOR_KEY")
	if key == "" {
		key = devCursorKey
	}
	c, err := apicore.NewCursorCodec([]byte(key))
	if err != nil {
		log.Fatalf("cursor key: %v", err)
	}
	return c
}

// listHash is the filter hash of the list endpoint. The demo list has no
// filters, so it is the empty-params hash.
var listHash = apicore.FilterHash(nil)

// encodeCursor mints a cursor for the page that starts at offset. The
// offset is the sort key; id is the user at that offset (empty past the end).
func encodeCursor(dir string, offset int, id string) string {
	tok, err := codec.Encode(apicore.Cursor{D: dir, H: listHash, ID: id, K: []any{offset}})
	if err != nil {
		log.Fatalf("encode cursor: %v", err)
	}
	return tok
}

// decodeCursor verifies a cursor and returns its offset. Decode failures
// map to the catalog problem (400) through *CursorError.
func decodeCursor(c string) (int, error) {
	cur, err := codec.Decode(c, apicore.WithExpectedHash(listHash))
	if err != nil {
		return 0, err
	}
	if len(cur.K) != 1 {
		return 0, &apicore.CursorError{Code: "request.invalid_cursor"}
	}
	o, ok := cur.K[0].(int64)
	if !ok || o < 0 {
		return 0, &apicore.CursorError{Code: "request.invalid_cursor"}
	}
	return int(o), nil
}

// ---- handlers ----

func (s *server) users(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.list(w, r)
	case http.MethodPost:
		s.create(w, r)
	default:
		methodNotAllowed(w, r, "GET", "POST")
	}
}

func (s *server) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	pp, err := apicore.ParsePageParams(q, apicore.PageParamsOptions{DefaultLimit: 20, MaxLimit: 100})
	if err != nil {
		failWith(w, r, apicore.ProblemFromError(err))
		return
	}
	limit := pp.Limit
	offset := 0
	cursor := pp.After
	if cursor == nil {
		cursor = pp.Before
	}
	if cursor != nil {
		o, err := decodeCursor(*cursor)
		if err != nil {
			param := "after"
			if pp.Before != nil {
				param = "before"
			}
			var ce *apicore.CursorError
			if errors.As(err, &ce) {
				failWith(w, r, ce.Problem(apicore.WithParameter(param)))
			} else {
				failWith(w, r, apicore.ProblemFromError(err))
			}
			return
		}
		offset = o
	}
	s.st.mu.Lock()
	all := s.st.users
	total := len(all)
	if offset > total {
		offset = total
	}
	end := min(offset+limit, total)
	items := make([]any, 0, end-offset)
	for _, u := range all[offset:end] {
		items = append(items, u.resource())
	}
	idAt := func(i int) string {
		if i >= 0 && i < total {
			return all[i].ID
		}
		return ""
	}
	nextID, selfID, prevID := idAt(end), idAt(offset), idAt(max(offset-limit, 0))
	s.st.mu.Unlock()

	// SPEC 11.1: self is the cursor that gets this same page again, not a URL.
	page := &apicore.Page{Limit: limit, HasNext: end < total, HasPrev: offset > 0, Self: encodeCursor(apicore.CursorNext, offset, selfID)}
	if page.HasNext {
		c := encodeCursor(apicore.CursorNext, end, nextID)
		page.Next = &c
	}
	if page.HasPrev {
		c := encodeCursor(apicore.CursorPrev, max(offset-limit, 0), prevID)
		page.Prev = &c
	}
	env, err := apicore.List(items, page, apicore.WithKind("user"), apicore.WithMeta(metaFor(r)))
	send(w, r, env, err)
}

func (s *server) one(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	switch r.Method {
	case http.MethodGet:
		s.st.mu.Lock()
		var found *user
		for _, u := range s.st.users {
			if u.ID == id {
				c := u
				found = &c
			}
		}
		s.st.mu.Unlock()
		if found == nil {
			s.notFound(w, r)
			return
		}
		if apicore.ETagMatches(r.Header.Get("If-None-Match"), found.Version) {
			apicore.WriteNotModified(w, r, found.Version)
			return
		}
		env, err := apicore.One(found.resource(), apicore.WithMeta(metaFor(r)))
		send(w, r, env, err)
	case http.MethodDelete:
		s.st.mu.Lock()
		idx := -1
		for i, u := range s.st.users {
			if u.ID == id {
				idx = i
			}
		}
		if idx >= 0 {
			s.st.users = append(s.st.users[:idx:idx], s.st.users[idx+1:]...)
		}
		s.st.mu.Unlock()
		if idx < 0 {
			s.notFound(w, r)
			return
		}
		env, err := apicore.Empty(apicore.WithMeta(metaFor(r)))
		send(w, r, env, err)
	default:
		methodNotAllowed(w, r, "GET", "DELETE")
	}
}

type input struct {
	Name  *string `json:"name"`
	Email *string `json:"email"`
}

// validate returns the issues for one create input.
func validate(in input) []apicore.Problem {
	var issues []apicore.Problem
	if in.Name == nil || strings.TrimSpace(*in.Name) == "" {
		issues = append(issues, problem("validation.required", apicore.WithMessage("name is required"),
			apicore.WithPointer("/name"), apicore.WithArgs(map[string]apicore.Arg{"field": strArg("name")})))
	} else if len([]rune(*in.Name)) > 64 {
		issues = append(issues, problem("validation.too_long", apicore.WithMessage("name must be at most 64 characters"),
			apicore.WithPointer("/name"), apicore.WithArgs(map[string]apicore.Arg{"field": strArg("name"), "max": {Raw: 64}})))
	}
	if in.Email == nil || strings.TrimSpace(*in.Email) == "" {
		issues = append(issues, problem("validation.required", apicore.WithMessage("email is required"),
			apicore.WithPointer("/email"), apicore.WithArgs(map[string]apicore.Arg{"field": strArg("email")})))
	}
	return issues
}

// insert validates and stores one user; callers hold no lock.
func (s *server) insert(in input) (user, []apicore.Problem) {
	if issues := validate(in); len(issues) > 0 {
		return user{}, issues
	}
	s.st.mu.Lock()
	defer s.st.mu.Unlock()
	if s.st.emailTaken(*in.Email) {
		return user{}, []apicore.Problem{problem("conflict.duplicate", apicore.WithMessage("a user with that email already exists"),
			apicore.WithPointer("/email"), apicore.WithArgs(map[string]apicore.Arg{"field": strArg("email")}))}
	}
	u := user{ID: newID(), Name: *in.Name, Email: *in.Email, Version: "1"}
	s.st.users = append(s.st.users, u)
	return u, nil
}

func (s *server) create(w http.ResponseWriter, r *http.Request) {
	var in input
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		malformed(w, r, "request body is not valid JSON")
		return
	}
	u, issues := s.insert(in)
	if len(issues) > 0 {
		fail(w, r, issues...)
		return
	}
	env, err := apicore.One(u.resource(), apicore.WithStatus(201), apicore.WithMeta(metaFor(r)))
	send(w, r, env, err, apicore.WithLocation("/users/"+u.ID))
}

func (s *server) batchCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, r, "POST")
		return
	}
	var body struct {
		Items *[]input `json:"items"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Items == nil || len(*body.Items) == 0 {
		malformed(w, r, "body must be JSON with a non-empty items array")
		return
	}
	items := make([]apicore.BatchItem, 0, len(*body.Items))
	for i, in := range *body.Items {
		u, issues := s.insert(in)
		if len(issues) > 0 {
			for j := range issues {
				idx := i
				issues[j].Index = &idx
			}
			items = append(items, apicore.BatchItem{Index: i, Outcome: apicore.ItemOutcomeFailure, Status: issues[0].Status, Issues: issues})
			continue
		}
		items = append(items, apicore.BatchItem{Index: i, Outcome: apicore.ItemOutcomeSuccess, Status: 201, Data: u.resource(), Issues: []apicore.Problem{}})
	}
	env, err := apicore.FromBatch(items, apicore.WithMeta(metaFor(r)))
	send(w, r, env, err)
}

func (s *server) unavailable(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, r, "GET")
		return
	}
	fail(w, r, problem("dependency.unavailable", apicore.WithMessage("a downstream dependency is unavailable"), apicore.WithRetryAfterS(30)))
}

// ---- cached endpoints (api-core 0.4, Fragmented Keys adapter) ----

// userFragment is the cached fragment for one user: tagged user:<id>, 60s TTL.
func userFragment(id string) apicore.Fragment {
	return apicore.Fragment{Name: "user", Tags: []apicore.Tag{{Entity: "user", ID: id}}, TTL: 60 * time.Second}
}

// cachedUser handles /cached/users/{ref}: GET {id} reads through the cache,
// POST {id}:touch invalidates the user's tag. (A ServeMux wildcard must be a
// whole segment, so the ":touch" verb is split off here.)
func (s *server) cachedUser(w http.ResponseWriter, r *http.Request) {
	ref := r.PathValue("ref")
	if id, ok := strings.CutSuffix(ref, ":touch"); ok {
		s.touch(w, r, id)
		return
	}
	if r.Method != http.MethodGet {
		methodNotAllowed(w, r, "GET")
		return
	}
	s.st.mu.Lock()
	var found *user
	for _, u := range s.st.users {
		if u.ID == ref {
			c := u
			found = &c
		}
	}
	s.st.mu.Unlock()
	if found == nil {
		s.notFound(w, r)
		return
	}
	f := userFragment(found.ID)
	etag, matched, err := apicore.Revalidate(r.Context(), r, f)
	if err != nil {
		failWith(w, r, problem("dependency.unavailable", apicore.WithMessage("cache unavailable"), apicore.WithRetryAfterS(5)))
		return
	}
	if matched {
		apicore.WriteNotModified(w, r, etag)
		return
	}
	// The resource version is the vtag digest, so the ETag header follows
	// invalidation; a stored payload carries the version of its own key.
	version := strings.Trim(strings.TrimPrefix(etag, "W/"), `"`)
	v, err := apicore.Fetch(r.Context(), f, func() (map[string]any, error) {
		res := found.resource()
		if version != "" {
			res["version"] = version
		}
		return res, nil
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	env, err := apicore.One(v, apicore.WithMeta(metaFor(r)))
	send(w, r, env, err)
}

func (s *server) touch(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, r, "POST")
		return
	}
	if err := apicore.Invalidate(r.Context(), apicore.Tag{Entity: "user", ID: id}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	env, err := apicore.Empty(apicore.WithStatus(202), apicore.WithMeta(metaFor(r)))
	send(w, r, env, err)
}

// cacheHandler picks the FK handler: Redis (django-redis compatible) when
// DEMO_REDIS_ADDR is set, else in-process memory.
func cacheHandler() fragkeys.CacheHandler {
	if addr := os.Getenv("DEMO_REDIS_ADDR"); addr != "" {
		log.Printf("cache: redis at %s", addr)
		return djangoredis.New(redis.NewClient(&redis.Options{Addr: addr}), djangoredis.WithGroupName("redis"))
	}
	log.Printf("cache: in-process memory")
	return fragkeys.NewMemoryHandler("memory")
}

func main() {
	s := &server{st: newStore()}
	fk := fkstore.New(cacheHandler())
	cache := apicore.Cache{Stores: map[string]apicore.Store{"": fk}, Invalidator: fk}
	mux := http.NewServeMux()
	mux.HandleFunc("/users", s.users)
	mux.HandleFunc("/users/{id}", s.one)
	mux.HandleFunc("/users:batchCreate", s.batchCreate)
	mux.HandleFunc("/simulate/unavailable", s.unavailable)
	mux.HandleFunc("/cached/users/{ref}", s.cachedUser)
	mux.HandleFunc("/", s.notFound)

	port := os.Getenv("PORT")
	if port == "" {
		port = "4102"
	}
	log.Printf("demo-go listening on :%s", port)
	log.Fatal(http.ListenAndServe(":"+port, apicore.RequestIDMiddleware(apicore.CacheMiddleware(mux, cache))))
}
