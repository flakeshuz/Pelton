//go:build js && wasm

package storage

// maxOpenConns keeps Node's synchronous SQLite calls on one connection so
// database/sql can queue goroutines without blocking the WASM event loop.
const maxOpenConns = 1
