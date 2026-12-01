//go:build !js || !wasm

package desktop

import (
	"fmt"
	"strconv"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

var notifySeq atomic.Int64

func (a *App) deliverNotification(n notification) error {
	if a.notifier == nil || !a.notifyReady.Load() {
		return nil
	}
	if ok, err := a.notifier.RequestNotificationAuthorization(); err != nil || !ok {
		return fmt.Errorf("pelton: notifications not allowed: %v", err)
	}
	data := map[string]any{}
	if n.messageID > 0 {
		data[notifyDataMessageID] = n.messageID
	}
	if n.feedEntryID > 0 {
		data[notifyDataFeedEntry] = n.feedEntryID
	}
	if n.chatRoom != "" {
		data[notifyDataChatRoom] = n.chatRoom
	}
	options := notifications.NotificationOptions{
		ID:    "pelton-" + strconv.FormatInt(notifySeq.Add(1), 10),
		Title: n.title,
		Body:  n.body,
		Data:  data,
		Sound: &notifications.NotificationSound{Silent: true},
	}
	if n.actions && n.messageID > 0 {
		lang := a.stringSetting(settingLanguage, "en")
		actions := enabledNotifyActions(func(key string) bool { return a.boolSetting(key, true) })
		if len(actions) > 0 {
			if category, ok := a.ensureNotifyCategory(actions, lang, notifyStringsFor(lang)); ok {
				options.CategoryID = category
				return a.notifier.SendNotificationWithActions(options)
			}
		}
	}
	return a.notifier.SendNotification(options)
}

func (a *App) onNotificationResponse(result notifications.NotificationResult) {
	if result.Error != nil {
		a.log.Warn("notification response", "err", result.Error)
		return
	}
	go func() {
		if err := dispatchNotificationResponse(a.notifyHandlers(), result.Response); err != nil {
			a.log.Warn("notification button", "action", result.Response.ActionIdentifier, "err", err)
		}
	}()
}

func (a *App) openFromNotification(messageID int64) {
	a.showWindow()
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
