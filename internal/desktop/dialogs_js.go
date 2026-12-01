//go:build js && wasm

package desktop

import "errors"

var errBrowserFileDialogUnavailable = errors.New("pelton: native file dialogs are unavailable in browser mode")

type fileFilter struct {
	DisplayName string
	Pattern     string
}

type openDialogOptions struct {
	Title      string
	Filters    []fileFilter
	Directory  string
	ShowHidden bool
}

type saveDialogOptions struct {
	Title           string
	DefaultFilename string
	Filters         []fileFilter
}

func (a *App) openFileDialog(openDialogOptions) (string, error) {
	return "", errBrowserFileDialogUnavailable
}

func (a *App) openMultipleFilesDialog(openDialogOptions) ([]string, error) {
	return nil, errBrowserFileDialogUnavailable
}

func (a *App) openDirectoryDialog(openDialogOptions) (string, error) {
	return "", errBrowserFileDialogUnavailable
}

func (a *App) saveFileDialog(saveDialogOptions) (string, error) {
	return "", errBrowserFileDialogUnavailable
}
