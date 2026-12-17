module github.com/noizu-labs/api-core/demo/go

go 1.25.0

require (
	github.com/noizu-labs-fragmented-keys/fragmented-keys-go v0.2.0
	github.com/noizu-labs/api-core/go v0.4.0
	github.com/noizu-labs/api-core/go/fragkeys v0.0.0
	github.com/redis/go-redis/v9 v9.22.0
)

require (
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	go.uber.org/atomic v1.11.0 // indirect
	golang.org/x/sys v0.30.0 // indirect
)

replace github.com/noizu-labs/api-core/go => ../../go

replace github.com/noizu-labs/api-core/go/fragkeys => ../../go/fragkeys
