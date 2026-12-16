package apicore

// RequestMeta is the request identity for log collation and tracing.
// Optional fields are omitted when unset; id, received_at and duration_ms
// are always encoded. See SPEC.md sections 12.3 and 15.
type RequestMeta struct {
	ID         string `json:"id"`
	ParentID   string `json:"parent_id,omitempty"`
	TraceID    string `json:"trace_id,omitempty"`
	Reason     string `json:"reason,omitempty"`
	DeviceID   string `json:"device_id,omitempty"`
	SessionID  string `json:"session_id,omitempty"`
	ReceivedAt string `json:"received_at"`
	DurationMs int    `json:"duration_ms"`
}

// CacheMeta is the application cache data. For a list it is one aggregate
// for all entries. expires_at and ttl_s are null-preserving pointers and
// are always encoded; vtags is optional. See SPEC.md sections 13.1 and 15.
type CacheMeta struct {
	Status          string   `json:"status"`
	Layer           string   `json:"layer"`
	StoredAt        string   `json:"stored_at"`
	ExpiresAt       *string  `json:"expires_at"`
	TTLS            *int     `json:"ttl_s"`
	AgeS            int      `json:"age_s"`
	Invalidation    []string `json:"invalidation"`
	OriginRequestID string   `json:"origin_request_id"`
	Vtags           []string `json:"vtags,omitempty"`
}

// Cache status values. See SPEC.md section 13.1.
const (
	CacheStatusHit        = "hit"
	CacheStatusMiss       = "miss"
	CacheStatusPartial    = "partial"
	CacheStatusStale      = "stale"
	CacheStatusRevalidate = "revalidated"
	CacheStatusBypass     = "bypass"
)

// Meta is the request, cache and version data. It is in all responses with
// a body. cache is null-preserving and always encoded. See SPEC.md sections
// 4.2 and 15.
type Meta struct {
	Request    RequestMeta `json:"request"`
	Cache      *CacheMeta  `json:"cache"`
	APIVersion string      `json:"api_version"`
	Locale     string      `json:"locale"`
}
