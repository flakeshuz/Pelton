//go:build js && wasm

package cli

import "errors"

func launcher(_, _ string) func([]string) error {
	return func([]string) error {
		return errors.New("desktop app launching is unavailable in the web runtime")
	}
}
