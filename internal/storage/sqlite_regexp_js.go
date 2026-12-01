//go:build js && wasm

package storage

import (
	"syscall/js"
)

var regexpJSFunc js.Func

func registerRegexpFunction() {
	regexpJSFunc = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) != 2 || args[0].Type() != js.TypeString {
			return float64(0)
		}
		value := ""
		if args[1].Type() == js.TypeString {
			value = args[1].String()
		}
		if regexpMatches(args[0].String(), value) {
			return float64(1)
		}
		return float64(0)
	})
	js.Global().Set("peltonRegexp", regexpJSFunc)
}
