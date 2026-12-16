// resource.go — agent-context
// purpose: Resource wire type; consumers wrap it for domain fields
// owns: Resource struct (kind/ref/version + optional _cache)
// works-with:
//   - meta.go#CacheMeta — the optional per-item _cache object
//   - build.go#kindOfResource — derives envelope kinds from it
//
// invariants: ref omitted when empty (Elixir lane parity); _cache omitted
//
//	when nil (§13.3 list items only)
//
// refreshed: 2026-12-16 api-core-0.1.0-go-cycle0
package apicore

// Resource is one domain object. See SPEC.md sections 5 and 15.
//
// Extra domain fields are not part of this struct: consumers wrap Resource
// in their own struct or decode the envelope Data as a generic map. The
// optional _cache field is only sent for list items that carry per-item
// cache data. See SPEC.md section 13.3.
type Resource struct {
	Kind    string     `json:"kind" example:"user"`
	Ref     string     `json:"ref,omitempty" example:"ref.user.u_8Hk2pQ1x"`
	Version string     `json:"version" example:"17"`
	Cache   *CacheMeta `json:"_cache,omitempty"`
}
