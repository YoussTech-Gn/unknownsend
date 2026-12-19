// Package scenario holds end-to-end scenarios that need a daftar-sync server
// binary. The tests carry the build tag `scenario`, so `go test ./...` skips
// them. Run them with:
//
//	DAFTAR_SYNC_BIN=/path/to/daftar-sync/target/debug/server \
//	SABAR_DATABASE_URL=postgres://user:pass@host:port/db?sslmode=disable \
//	go test -tags scenario ./test/scenario
//
// A scenario needs python3 on the PATH, to write events into the ledger file the
// way a device that syncs would.
package scenario
