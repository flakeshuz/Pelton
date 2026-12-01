//go:build js && wasm

package desktop

import (
	"encoding/json"
	"fmt"
	"syscall/js"
)

func (a *App) emitRuntimeEvent(name string, payload any) {
	emit := js.Global().Get("peltonEmit")
	if emit.Type() != js.TypeFunction {
		a.log.Warn("browser event bridge is unavailable", "event", name)
		return
	}
	data, err := json.Marshal(payload)
	if err != nil {
		a.log.Error("encode browser event", "event", name, "err", err)
		return
	}
	if err := callJS(emit, name, string(data)); err != nil {
		a.log.Warn("send browser event", "event", name, "err", err)
	}
}

func callJS(function js.Value, args ...any) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("JavaScript callback failed: %v", recovered)
		}
	}()
	function.Invoke(args...)
	return nil
}
