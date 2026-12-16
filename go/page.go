package apicore

// Page is the cursor pagination data for list responses.
// next and prev are null-preserving pointers and are always encoded;
// total is the only optional field. See SPEC.md sections 11.1 and 15.
type Page struct {
	Limit   int     `json:"limit" example:"20"`
	HasNext bool    `json:"has_next"`
	HasPrev bool    `json:"has_prev"`
	Next    *string `json:"next" example:"c1.eyJkIjoibmV4dCJ9.sig" extensions:"x-nullable"`
	Prev    *string `json:"prev" extensions:"x-nullable"`
	Self    string  `json:"self" example:"c1.eyJkIjoibmV4dCJ9.sig"`
	Total   int     `json:"total,omitempty" example:"42"`
}
