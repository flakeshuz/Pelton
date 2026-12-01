//go:build !js || !wasm

package desktop

import (
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func (a *App) installSystemSleepLockHook() {
	if a.wapp == nil {
		return
	}
	a.wapp.Event.OnApplicationEvent(events.Common.SystemWillSleep, func(*application.ApplicationEvent) {
		a.lock.Lock()
		a.lockMailVaults()
	})
}

func (a *App) hideRuntimeWindows() []string {
	if a.wapp == nil {
		return nil
	}
	var hidden []string
	for _, window := range a.wapp.Window.GetAll() {
		if a.win != nil && window.Name() == a.win.Name() {
			continue
		}
		if window.IsVisible() {
			window.Hide()
			hidden = append(hidden, window.Name())
		}
	}
	return hidden
}

func (a *App) restoreRuntimeWindows(names []string) {
	if a.wapp == nil {
		return
	}
	for _, name := range names {
		if window, ok := a.wapp.Window.GetByName(name); ok {
			window.Show()
		}
	}
}
