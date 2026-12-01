//go:build js && wasm

package desktop

type runtimeApp struct{}
type runtimeWindow struct{}
type runtimeWindowOptions struct{}
type runtimeMenuItem struct{}
type runtimeDock struct{}

type nativeTheme int

const (
	nativeThemeSystem nativeTheme = iota
	nativeThemeDark
	nativeThemeLight
)

type platformState struct {
	wapp               *runtimeApp
	win                *runtimeWindow
	windowOptions      runtimeWindowOptions
	dock               *runtimeDock
	mailMenuItems      []*runtimeMenuItem
	mailActionsEnabled bool
}
