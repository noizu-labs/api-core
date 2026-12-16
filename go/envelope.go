// Package apicore implements the api-core response envelope format.
//
// The reference definition of the wire format is SPEC.md section 15
// (TypeScript types). Every struct in this package encodes and decodes
// the identical JSON. See SPEC.md sections 3-14 for the invariants that
// validate.go enforces.
package apicore

// Outcome is the result of the request: success, partial or failure. See SPEC.md section 6.
type Outcome string

// Outcome values. See SPEC.md sections 4 and 6.
const (
	OutcomeSuccess Outcome = "success"
	OutcomePartial Outcome = "partial"
	OutcomeFailure Outcome = "failure"
)

// Envelope is the top-level JSON object of every response body.
// All seven fields are always encoded: omitempty is never used on them.
// An empty value is null or []. See SPEC.md sections 3 rule 2 and 4.
type Envelope struct {
	Outcome    Outcome   `json:"outcome" swaggertype:"string" enums:"success,partial,failure" example:"success"`
	Status     int       `json:"status" example:"200"`
	Kind       string    `json:"kind" example:"user"`
	Data       any       `json:"data" extensions:"x-nullable"`
	Pagination *Page     `json:"pagination" extensions:"x-nullable"`
	Issues     []Problem `json:"issues"`
	Meta       Meta      `json:"meta"`
}
