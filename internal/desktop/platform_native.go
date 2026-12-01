//go:build !js || !wasm

package desktop

import (
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/dock"
)

type runtimeApp = application.App
type runtimeWindow = application.WebviewWindow
type runtimeWindowOptions = application.WebviewWindowOptions
type runtimeMenuItem = application.MenuItem
type runtimeDock = dock.DockService

type platformState struct {
	wapp               *runtimeApp
	win                *runtimeWindow
	windowOptions      runtimeWindowOptions
	dock               *runtimeDock
	mailMenuItems      []*runtimeMenuItem
	mailActionsEnabled bool
}
