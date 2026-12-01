//go:build !js || !wasm

package storage

import "fmt"

func dataSourceName(path string) string {
	const params = "_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(15000)&_txlock=immediate"
	return fmt.Sprintf("file:%s?%s", path, params)
}
