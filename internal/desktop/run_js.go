//go:build js && wasm

package desktop

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall/js"

	"github.com/peltonapp/Pelton/internal/credentials"
	"github.com/peltonapp/Pelton/internal/logging"
	"github.com/peltonapp/Pelton/internal/storage"
	"github.com/peltonapp/Pelton/internal/webbridge"
)

type Config struct {
	Assets          embed.FS
	Version         string
	LicenseManifest string
	ProgramLicense  string
	TrayIcon        []byte
	DemoMode        bool
	Channel         string
}

type wasmActiveCall struct {
	cancel context.CancelFunc
}

func Run(cfg Config) error {
	defer logging.Guard("running the WASM app")
	credentials.UseService(storage.DataDirName(cfg.Channel))
	app := newApp(cfg.Version, cfg.Channel)
	app.debug = debugForced(os.Args[2:])
	app.licenseManifest = cfg.LicenseManifest
	app.programLicense = cfg.ProgramLicense
	app.demoMode = cfg.DemoMode
	app.webMode = true

	invoker, err := newWebInvoker(app)
	if err != nil {
		return fmt.Errorf("pelton: prepare WASM bindings: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app.startup(ctx)

	stop := make(chan struct{})
	var stopOnce sync.Once
	var calls sync.Map
	invokeFunc := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) != 1 || args[0].Type() != js.TypeString {
			return rejectedPromise("TypeError", "binding call must be JSON text")
		}
		raw := args[0].String()
		executor := js.FuncOf(func(_ js.Value, promiseArgs []js.Value) any {
			resolve, reject := promiseArgs[0], promiseArgs[1]
			go func() {
				var call webbridge.Call
				if err := json.Unmarshal([]byte(raw), &call); err != nil {
					reject.Invoke(jsError("TypeError", err.Error()))
					return
				}
				callCtx, callCancel := context.WithCancel(ctx)
				if call.CallID != "" {
					active := &wasmActiveCall{cancel: callCancel}
					calls.Store(call.CallID, active)
					defer calls.CompareAndDelete(call.CallID, active)
				}
				defer callCancel()
				result, err := invoker.Invoke(callCtx, call)
				if err != nil {
					reject.Invoke(invocationJSError(err))
					return
				}
				encoded, err := json.Marshal(result)
				if err != nil {
					reject.Invoke(jsError("RuntimeError", err.Error()))
					return
				}
				value := js.Global().Get("JSON").Call("parse", string(encoded))
				resolve.Invoke(value)
			}()
			return nil
		})
		promise := js.Global().Get("Promise").New(executor)
		executor.Release()
		return promise
	})
	cancelFunc := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 1 && args[0].Type() == js.TypeString {
			if cancel, ok := calls.Load(args[0].String()); ok {
				cancel.(*wasmActiveCall).cancel()
			}
		}
		return nil
	})
	stopFunc := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		stopOnce.Do(func() { close(stop) })
		return nil
	})
	js.Global().Set("peltonInvoke", invokeFunc)
	js.Global().Set("peltonCancel", cancelFunc)
	js.Global().Set("peltonShutdown", stopFunc)

	hostReady := js.Global().Get("peltonHostReady")
	if hostReady.Type() != js.TypeFunction {
		invokeFunc.Release()
		cancelFunc.Release()
		stopFunc.Release()
		return errors.New("pelton: Node host readiness callback is unavailable")
	}
	hostReady.Invoke()
	<-stop
	calls.Range(func(_, value any) bool {
		value.(*wasmActiveCall).cancel()
		return true
	})
	app.shutdown()
	js.Global().Set("peltonInvoke", js.Undefined())
	js.Global().Set("peltonCancel", js.Undefined())
	js.Global().Set("peltonShutdown", js.Undefined())
	invokeFunc.Release()
	cancelFunc.Release()
	stopFunc.Release()
	return nil
}

func RunWeb(cfg Config) error {
	return Run(cfg)
}

func rejectedPromise(kind, message string) js.Value {
	return js.Global().Get("Promise").Call("reject", jsError(kind, message))
}

func invocationJSError(err error) js.Value {
	kind := "RuntimeError"
	var invocationError interface{ Kind() string }
	if errors.As(err, &invocationError) {
		kind = invocationError.Kind()
	}
	return jsError(kind, err.Error())
}

func jsError(kind, message string) js.Value {
	value := js.Global().Get("Error").New(message)
	value.Set("kind", kind)
	return value
}
