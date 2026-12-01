//go:build !js || !wasm

package desktop

import (
	"context"

	"github.com/peltonapp/Pelton/internal/storage"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// ServiceStartup opens the store and starts Pelton's backend services before
// Wails begins the native event loop.
func (a *App) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	a.startup(ctx)
	return nil
}

func (a *App) createWindow() {
	if a.wapp == nil {
		return
	}
	a.win = a.wapp.Window.NewWithOptions(a.windowOptions)
	a.win.RegisterHook(events.Common.WindowClosing, a.onWindowClosing)
	a.win.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		a.domReady()
	})
	a.win.OnWindowEvent(events.Common.WindowFilesDropped, a.onFilesDropped)
}

func (a *App) domReady() {
	<-a.storeReady
	a.keepOnScreen()
	a.applyNativeTheme(a.stringSetting(storage.SettingTheme, defaultTheme))
}
