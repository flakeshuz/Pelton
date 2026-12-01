//go:build js && wasm

package desktop

import (
	"errors"
	"syscall/js"
)

type notificationCenter interface{}

func (a *App) deliverNotification(n notification) error {
	if js.Global().Get("peltonEmit").Type() != js.TypeFunction {
		return errors.New("pelton: browser notification event bridge is unavailable")
	}
	a.emit("notification:display", struct {
		Title     string `json:"title"`
		Body      string `json:"body"`
		MessageID int64  `json:"messageId,omitempty"`
		FeedID    int64  `json:"feedEntryId,omitempty"`
		ChatRoom  string `json:"chatRoom,omitempty"`
		Actions   bool   `json:"actions,omitempty"`
	}{
		Title: n.title, Body: n.body, MessageID: n.messageID,
		FeedID: n.feedEntryID, ChatRoom: n.chatRoom, Actions: n.actions,
	})
	return nil
}

func (a *App) openFromNotification(messageID int64) {
	if a.store == nil {
		return
	}
	m, err := a.store.GetMessage(a.ctx, messageID)
	if err != nil {
		a.log.Warn("open the message a notification was about", "id", messageID, "err", err)
		return
	}
	a.emit(EventOpenMessage, OpenMessageEvent{
		MessageID: m.ID,
		AccountID: m.AccountID,
		FolderID:  m.FolderID,
	})
}
