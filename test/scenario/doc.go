// Package scenario holds end-to-end scenarios that need a SaleFacts server
// binary. The tests carry the build tag `scenario`, so `go test ./...` skips
// them. Run them with:
//
//	SALEFACTS_BIN=/path/to/salefacts/target/debug/server \
//	UNKNOWNSEND_DATABASE_URL=postgres://user:pass@host:port/db?sslmode=disable \
//	go test -tags scenario ./test/scenario
//
// A scenario needs python3 on the PATH, to write events into the ledger file the
// way a device that syncs would.
package scenario
