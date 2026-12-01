//go:build js && wasm

package desktop

func (a *App) installSystemSleepLockHook() {}

func (a *App) hideRuntimeWindows() []string {
	return nil
}

func (a *App) restoreRuntimeWindows([]string) {}
