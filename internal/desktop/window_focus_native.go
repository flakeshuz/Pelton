//go:build !js || !wasm

package desktop

func (a *App) windowIsFocused() bool {
	return a.win != nil && a.win.IsFocused()
}
