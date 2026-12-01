//go:build js && wasm

package storage

func dataSourceName(path string) string {
	return path
}
