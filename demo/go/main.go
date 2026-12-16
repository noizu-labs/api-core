// Command demo-go serves the shared api-core demo "user" API (see ../README.md).
package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"log"
	"math/big"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	apicore "github.com/noizu-labs/api-core/go"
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

// metaFor builds meta from the identity the middleware attached to the request.
func metaFor(r *http.Request) apicore.Meta {
	id, _ := apicore.FromContext(r.Context())
	start, ok := apicore.StartFromContext(r.Context())
	if !ok {
		start = time.Now()
	}
	return apicore.Meta{
		Request:    apicore.IdentityToRequestMeta(id, time.Since(start).Milliseconds(), start),
		APIVersion: apiVersion,
		Locale:     "en",
	}
}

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
	env, err := apicore.Failure("error", nil, issues, apicore.WithStatus(issues[0].Status), apicore.WithMeta(metaFor(r)))
	send(w, r, env, err)
}

func strArg(s string) apicore.Arg { return apicore.Arg{Raw: s} }

type server struct{ st *store }

func (s *server) notFound(w http.ResponseWriter, r *http.Request) {
	fail(w, r, problem("not_found.resource", apicore.WithMessage("resource not found")))
}

func methodNotAllowed(w http.ResponseWriter, r *http.Request, allow string) {
	w.Header().Set("Allow", allow)
	fail(w, r, problem("request.method_not_allowed", apicore.WithMessage("method "+r.Method+" not allowed")))
}

func malformed(w http.ResponseWriter, r *http.Request, msg string, opts ...apicore.ProblemOption) {
	fail(w, r, problem("request.malformed", append([]apicore.ProblemOption{apicore.WithMessage(msg)}, opts...)...))
}

// ---- cursors ----

func encodeCursor(offset int) string {
	b, _ := json.Marshal(map[string]int{"o": offset})
	return "c1." + base64.RawURLEncoding.EncodeToString(b)
}

func decodeCursor(c string) (int, bool) {
	rest, ok := strings.CutPrefix(c, "c1.")
	if !ok {
		return 0, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(rest, "="))
	if err != nil {
		return 0, false
	}
	var v struct {
		O *int `json:"o"`
	}
	if json.Unmarshal(raw, &v) != nil || v.O == nil || *v.O < 0 {
		return 0, false
	}
	return *v.O, true
}

// ---- handlers ----

func (s *server) users(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.list(w, r)
	case http.MethodPost:
		s.create(w, r)
	default:
		methodNotAllowed(w, r, "GET, POST")
	}
}

func (s *server) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 20
	if v, ok := q["limit"]; ok {
		n, err := strconv.Atoi(v[0])
		if err != nil || n < 1 || n > 100 {
			malformed(w, r, "limit must be an integer between 1 and 100", apicore.WithParameter("limit"))
			return
		}
		limit = n
	}
	offset := 0
	if v, ok := q["after"]; ok {
		o, valid := decodeCursor(v[0])
		if !valid {
			fail(w, r, problem("request.invalid_cursor", apicore.WithMessage("the after cursor is not valid"), apicore.WithParameter("after")))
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
	s.st.mu.Unlock()

	// SPEC 11.1: self is the cursor that gets this same page again, not a URL.
	page := &apicore.Page{Limit: limit, HasNext: end < total, HasPrev: offset > 0, Self: encodeCursor(offset)}
	if page.HasNext {
		c := encodeCursor(end)
		page.Next = &c
	}
	if page.HasPrev {
		c := encodeCursor(max(offset-limit, 0))
		page.Prev = &c
	}
	env, err := apicore.List(items, page, apicore.WithKind("list<user>"), apicore.WithMeta(metaFor(r)))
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
		etag := `"` + found.Version + `"`
		if inm := r.Header.Get("If-None-Match"); inm != "" && etagMatches(inm, etag) {
			w.Header().Set("ETag", etag)
			w.WriteHeader(http.StatusNotModified)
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
		env, err := apicore.Success("empty", nil, nil, apicore.WithMeta(metaFor(r)))
		send(w, r, env, err)
	default:
		methodNotAllowed(w, r, "GET, DELETE")
	}
}

func etagMatches(header, etag string) bool {
	for _, p := range strings.Split(header, ",") {
		p = strings.TrimPrefix(strings.TrimSpace(p), "W/")
		if p == "*" || p == etag {
			return true
		}
	}
	return false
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
	env, err := apicore.FromBatch(items, apicore.WithKind("batch<user>"), apicore.WithMeta(metaFor(r)))
	send(w, r, env, err)
}

func (s *server) unavailable(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, r, "GET")
		return
	}
	fail(w, r, problem("dependency.unavailable", apicore.WithMessage("a downstream dependency is unavailable"), apicore.WithRetryAfterS(30)))
}

func main() {
	s := &server{st: newStore()}
	mux := http.NewServeMux()
	mux.HandleFunc("/users", s.users)
	mux.HandleFunc("/users/{id}", s.one)
	mux.HandleFunc("/users:batchCreate", s.batchCreate)
	mux.HandleFunc("/simulate/unavailable", s.unavailable)
	mux.HandleFunc("/", s.notFound)

	port := os.Getenv("PORT")
	if port == "" {
		port = "4102"
	}
	log.Printf("demo-go listening on :%s", port)
	log.Fatal(http.ListenAndServe(":"+port, apicore.RequestIDMiddleware(mux)))
}
