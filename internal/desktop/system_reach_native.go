//go:build !js || !wasm

package desktop

import "fmt"

func (a *App) setSystemClipboard(text string) error {
	if a.wapp == nil || !a.wapp.Clipboard.SetText(text) {
		return fmt.Errorf("pelton: the clipboard is not available")
	}
	return nil
}

func (a *App) readSystemClipboard() (string, error) {
	if a.wapp == nil {
		return "", fmt.Errorf("pelton: the clipboard is not available")
	}
	text, _ := a.wapp.Clipboard.Text()
	return text, nil
}

func (a *App) openExternalURL(url string) error {
	if a.wapp == nil {
		return fmt.Errorf("pelton: no browser to open the link in")
	}
	return a.wapp.Browser.OpenURL(url)
}
