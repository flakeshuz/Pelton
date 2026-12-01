//go:build js && wasm

package desktop

import (
	"errors"
	"syscall/js"
)

func (a *App) setSystemClipboard(string) error {
	return errors.New("pelton: script clipboard access is unavailable in browser mode")
}

func (a *App) readSystemClipboard() (string, error) {
	return "", errors.New("pelton: script clipboard access is unavailable in browser mode")
}

func (a *App) openExternalURL(url string) error {
	if js.Global().Get("peltonEmit").Type() != js.TypeFunction {
		return errors.New("pelton: browser link bridge is unavailable")
	}
	a.openURL(url)
	return nil
}
