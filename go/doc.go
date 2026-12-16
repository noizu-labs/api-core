// Package apicore implements the api-core response format: the envelope,
// problem catalog, request identity middleware and net/http writers.
//
// A typical handler:
//
//	mux.HandleFunc("GET /users/{id}", func(w http.ResponseWriter, r *http.Request) {
//		u, ok := store.Find(r.PathValue("id"))
//		if !ok {
//			p, _ := apicore.NewProblem("not_found.resource")
//			env, _ := apicore.Failure("error", nil, []apicore.Problem{p}, // status 404 from the issue
//				apicore.WithMeta(apicore.MetaFromRequest(r, "2026-12-01")))
//			apicore.Respond(w, r, &env)
//			return
//		}
//		if apicore.ETagMatches(r.Header.Get("If-None-Match"), u.Version) {
//			apicore.WriteNotModified(w, r, u.Version)
//			return
//		}
//		env, _ := apicore.One(u.Resource(), apicore.WithMeta(apicore.MetaFromRequest(r, "2026-12-01")))
//		apicore.Respond(w, r, &env)
//	})
//	http.ListenAndServe(":8080", apicore.RequestIDMiddleware(mux))
//
// Create with a 201 and Location: One(res, WithStatus(201)) then
// Respond(w, r, &env, WithLocation(path)). DELETE: Empty(). A 405: build the
// failure, then Respond(w, r, &env, WithAllow("GET", "POST")). Lists and
// batches take a bare kind: List(items, page, WithKind("user")) yields
// list<user>.
package apicore
