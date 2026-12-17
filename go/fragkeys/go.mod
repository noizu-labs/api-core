module github.com/noizu-labs/api-core/go/fragkeys

go 1.25.0

require (
	github.com/noizu-labs-fragmented-keys/fragmented-keys-go v0.1.0
	github.com/noizu-labs/api-core/go v0.4.0
)

// v0.4.0 of core is not tagged yet; resolve it from the sibling directory.
replace github.com/noizu-labs/api-core/go => ../
