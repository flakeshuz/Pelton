//go:build !js || !wasm

package storage

// maxOpenConns caps the native connection pool. SQLite allows one writer at a
// time, and the remaining connections serve readers.
const maxOpenConns = 8
