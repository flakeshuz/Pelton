//go:build !js || !wasm

package desktop

func (a *App) emitRuntimeEvent(name string, payload any) {
	a.wapp.Event.Emit(name, payload)
}
