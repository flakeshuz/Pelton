//go:build js && wasm

package desktop

import (
	"errors"
	"strings"
)

const (
	settingQuickCompose         = "quick_compose"
	settingQuickComposeShortcut = "quick_compose_shortcut"
)

var errQuickComposeSetting = errors.New("pelton: quick compose is changed in its own setting")

// QuickComposeStatusDTO is the state of the quick compose shortcut.
type QuickComposeStatusDTO struct {
	Enabled    bool   `json:"enabled"`
	Shortcut   string `json:"shortcut"`
	Registered bool   `json:"registered"`
	Wayland    bool   `json:"wayland"`
	Error      string `json:"error,omitempty"`
}

func defaultQuickComposeShortcut() string {
	return "Ctrl+Alt+M"
}

// GetQuickComposeStatus reports the stored shortcut; browser mode cannot hold a system-wide key.
func (a *App) GetQuickComposeStatus() QuickComposeStatusDTO {
	return QuickComposeStatusDTO{
		Enabled:  a.boolSetting(settingQuickCompose, false),
		Shortcut: a.stringSetting(settingQuickComposeShortcut, defaultQuickComposeShortcut()),
	}
}

// SetQuickCompose stores the shortcut while disabled and rejects enabling an unsupported global shortcut.
func (a *App) SetQuickCompose(enabled bool, shortcut string) (QuickComposeStatusDTO, error) {
	if err := a.ready(); err != nil {
		return QuickComposeStatusDTO{}, err
	}
	normalized, ok := normalizeBrowserQuickShortcut(shortcut)
	if !ok {
		status := a.GetQuickComposeStatus()
		status.Error = "invalid"
		return status, nil
	}
	if enabled {
		return QuickComposeStatusDTO{}, errors.New("pelton: system-wide quick compose is unavailable in browser mode")
	}
	if err := a.store.Set(a.ctx, settingQuickComposeShortcut, normalized); err != nil {
		return QuickComposeStatusDTO{}, err
	}
	if err := a.store.SetBool(a.ctx, settingQuickCompose, false); err != nil {
		return QuickComposeStatusDTO{}, err
	}
	return a.GetQuickComposeStatus(), nil
}

func normalizeBrowserQuickShortcut(shortcut string) (string, bool) {
	parts := strings.Split(strings.TrimSpace(shortcut), "+")
	if len(parts) < 2 {
		return "", false
	}
	key := strings.TrimSpace(parts[len(parts)-1])
	if len(key) == 1 && key[0] > ' ' && key[0] < 0x7f {
		key = strings.ToUpper(key)
	} else {
		key = strings.ToLower(key)
		if !quickShortcutNamedKey(key) {
			return "", false
		}
	}
	modifiers := []string{"Ctrl", "Option", "Alt", "Shift", "Cmd", "Super"}
	held := make(map[string]bool, len(modifiers))
	for _, part := range parts[:len(parts)-1] {
		found := false
		for _, modifier := range modifiers {
			if strings.EqualFold(strings.TrimSpace(part), modifier) {
				held[modifier] = true
				found = true
				break
			}
		}
		if !found {
			return "", false
		}
	}
	if !held["Ctrl"] && !held["Option"] && !held["Alt"] && !held["Cmd"] && !held["Super"] {
		return "", false
	}
	out := make([]string, 0, len(modifiers)+1)
	for _, modifier := range modifiers {
		if held[modifier] {
			out = append(out, modifier)
		}
	}
	return strings.Join(append(out, key), "+"), true
}

func quickShortcutNamedKey(key string) bool {
	switch key {
	case "space", "tab", "return", "escape", "backspace", "delete", "home", "end",
		"page up", "page down", "left", "right", "up", "down":
		return true
	}
	if len(key) >= 2 && key[0] == 'f' {
		var number int
		for _, r := range key[1:] {
			if r < '0' || r > '9' {
				return false
			}
			number = number*10 + int(r-'0')
		}
		return number >= 1 && number <= 12
	}
	return false
}
