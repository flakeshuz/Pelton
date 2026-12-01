//go:build js && wasm

package desktop

import "context"

func (a *App) SetWindowTitle(_ context.Context, title string) {
	if title != "" {
		a.emit("window:title", title)
	}
}

func (a *App) TitleBarDoubleClick() {}

func (a *App) ToggleFullscreen() {
	a.emit("window:fullscreen-toggle", nil)
}

func (a *App) IsFullscreen() bool {
	return a.webFullscreen.Load()
}

func (a *App) SetWebFullscreen(fullscreen bool) {
	a.webFullscreen.Store(fullscreen)
}

func (a *App) QuitApp() {
	a.quitApp()
}

func (a *App) HideApp() {
	a.hideApp()
}
