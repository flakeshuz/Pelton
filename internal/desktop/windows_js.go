//go:build js && wasm

package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
)

const EventComposeCloseRequest = "compose:close-request"

func (a *App) OpenMessageWindow(id int64, _ string) error {
	if err := a.ready(); err != nil {
		return err
	}
	message, err := a.store.GetMessage(a.ctx, id)
	if err != nil {
		return err
	}
	a.emit(EventOpenMessage, OpenMessageEvent{
		MessageID: message.ID,
		AccountID: message.AccountID,
		FolderID:  message.FolderID,
	})
	return nil
}

func (a *App) CloseCurrentWindow(context.Context) {
	a.emit(EventComposeCloseRequest, nil)
}

func (a *App) OpenComposeWindow(string) error {
	return errors.New("pelton: open compose tabs through the browser interface")
}

func (a *App) OpenComposeBrowserTab(session string) (string, error) {
	if err := a.ready(); err != nil {
		return "", err
	}
	return a.storeComposeHandoff(session)
}

func (a *App) storeComposeHandoff(session string) (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw)
	a.composeHandoff.Store(token, session)
	return token, nil
}

func (a *App) OpenOutboxWindow() error {
	if err := a.ready(); err != nil {
		return err
	}
	a.emit(EventMenu, "open-outbox")
	return nil
}

func (a *App) ShowMessageInMainWindow(id int64) {
	a.openFromNotification(id)
}

func (a *App) TakeComposeSession(token string) string {
	session, ok := a.composeHandoff.LoadAndDelete(token)
	if !ok {
		return ""
	}
	return session.(string)
}
