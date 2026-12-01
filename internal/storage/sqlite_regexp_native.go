//go:build !js || !wasm

package storage

import (
	"database/sql/driver"

	"modernc.org/sqlite"
)

func registerRegexpFunction() {
	sqlite.MustRegisterDeterministicScalarFunction("regexp", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		if regexpMatches(sqlText(args[0]), sqlText(args[1])) {
			return int64(1), nil
		}
		return int64(0), nil
	})
}

func sqlText(value driver.Value) string {
	switch text := value.(type) {
	case string:
		return text
	case []byte:
		return string(text)
	default:
		return ""
	}
}
