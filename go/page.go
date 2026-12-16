package apicore

// Page is the cursor pagination data for list responses.
// next and prev are null-preserving pointers and are always encoded;
// total is the only optional field. See SPEC.md sections 11.1 and 15.
type Page struct {
	Limit   int     `json:"limit"`
	HasNext bool    `json:"has_next"`
	HasPrev bool    `json:"has_prev"`
	Next    *string `json:"next"`
	Prev    *string `json:"prev"`
	Self    string  `json:"self"`
	Total   int     `json:"total,omitempty"`
}
