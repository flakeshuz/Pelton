//go:build js && wasm

package main

import (
	"encoding/json"
	"time"
	"syscall/js"

	"github.com/peltonapp/Pelton/internal/ical"
)

const maxCalendarBytes = 20 << 20

type inspectionResponse struct {
	Events    int      `json:"events"`
	Summaries []string `json:"summaries"`
	Tasks     int      `json:"tasks"`
	Error     string   `json:"error,omitempty"`
}

func main() {
	api := js.Global().Get("Object").New()
	api.Set("inspect", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) != 1 || args[0].Type() != js.TypeString {
			return encode(inspectionResponse{Error: "expected calendar text"})
		}
		data := []byte(args[0].String())
		if len(data) > maxCalendarBytes {
			return encode(inspectionResponse{Error: "the file is too large"})
		}
		inspection, err := ical.Inspect(data, time.Local)
		if err != nil {
			return encode(inspectionResponse{Error: err.Error()})
		}
		return encode(inspectionResponse{
			Events:    inspection.Events,
			Summaries: inspection.Summaries,
			Tasks:     inspection.Tasks,
		})
	}))
	js.Global().Set("peltonICS", api)
	js.Global().Call("postMessage", js.ValueOf("ready"))
	select {}
}

func encode(response inspectionResponse) string {
	data, err := json.Marshal(response)
	if err != nil {
		return `{"error":"could not encode calendar inspection"}`
	}
	return string(data)
}
