//go:build !js || !wasm

package storage

import (
	"strings"
	"testing"
)

func TestDataSourceNameSetsTheLockingParameters(t *testing.T) {
	dsn := dataSourceName("/tmp/pelton.db")

	for _, want := range []string{"journal_mode(WAL)", "foreign_keys(1)", "busy_timeout(", "_txlock=immediate"} {
		if !strings.Contains(dsn, want) {
			t.Errorf("dsn %q is missing %q", dsn, want)
		}
	}
}
