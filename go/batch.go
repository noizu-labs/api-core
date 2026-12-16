package apicore

// BatchItem is the result for one item of a batch request. index is its
// position in the request. See SPEC.md sections 10.1 and 15.
type BatchItem struct {
	Index   int       `json:"index"`
	Outcome Outcome   `json:"outcome"`
	Status  int       `json:"status"`
	Data    any       `json:"data"`
	Issues  []Problem `json:"issues"`
}

// Batch item outcome values. See SPEC.md section 10.1.
const (
	ItemOutcomeSuccess Outcome = "success"
	ItemOutcomeFailure Outcome = "failure"
)
