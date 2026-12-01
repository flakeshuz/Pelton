//go:build js && wasm

package desktop

import (
	"errors"
	"syscall/js"
)

const (
	closeActionBackground = "background"
	closeActionQuit       = "quit"
)

func (a *App) createWindow() {}

func (a *App) domReady() {
	<-a.storeReady
}

func (a *App) startTray() {}

func (a *App) stopTray() {}

func (a *App) setPlatformBadge(count int) {
	a.emit("browser:unread-badge", count)
}

func (a *App) applySavedGeometry(*runtimeWindowOptions) {}

func (a *App) keepOnScreen() {}

func (a *App) saveGeometry() {}

func (a *App) applyWindowMaterial(*runtimeWindowOptions) {}

func (a *App) WindowMaterialActive() bool {
	return false
}

func (a *App) wantsIntegratedFrame() bool {
	return false
}

func (a *App) applyWindowFrame(*runtimeWindowOptions) {
	a.integratedFrame = false
}

func (a *App) refreshWindowFrame() {}

func (a *App) WindowFrameIntegrated() bool {
	return false
}

func (a *App) MinimiseWindow() {}

func (a *App) ToggleMaximiseWindow() {}

func (a *App) IsWindowMaximised() bool {
	return false
}

func (a *App) RebuildMenu() {}

func (a *App) SetMailActionsEnabled(enabled bool) {
	a.mailActionsEnabled = enabled
}

func (a *App) windowIsFocused() bool {
	return a.webWindowFocused.Load()
}

func (a *App) SetWebWindowFocused(focused bool) {
	a.webWindowFocused.Store(focused)
}

func (a *App) showWindow() {
	a.emit("browser:focus", nil)
}

func (a *App) hideApp() {
	a.emit("browser:close-tab", nil)
}

func (a *App) quitApp() {
	a.quitRequested.Store(true)
	quit := js.Global().Get("peltonHostQuit")
	if quit.Type() != js.TypeFunction {
		a.log.Error("quit browser host", "err", errors.New("pelton: Node host shutdown callback is unavailable"))
		return
	}
	if err := callJS(quit); err != nil {
		a.log.Error("quit browser host", "err", err)
	}
}

func (a *App) hideOnClose() bool {
	return !a.quitRequested.Load() &&
		a.stringSetting(settingCloseAction, closeActionBackground) != closeActionQuit
}

func (a *App) CloseWindow() {
	if a.hideOnClose() {
		a.hideApp()
		return
	}
	a.quitApp()
}

func (a *App) openURL(url string) {
	a.emit("browser:open-url", struct {
		URL string `json:"url"`
	}{URL: url})
}

func (a *App) TrafficLights(string) TrafficLightsDTO {
	return TrafficLightsDTO{}
}
