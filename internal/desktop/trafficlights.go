//go:build !js || !wasm

package desktop

// TrafficLights reports where the window buttons sit in the main window, or
// in the compose window opened with the given token. The token
// outboxWindowToken names the send activity window.
func (a *App) TrafficLights(composeToken string) TrafficLightsDTO {
	if composeToken == "" {
		if a.win == nil {
			return TrafficLightsDTO{}
		}
		return measureTrafficLights(a.win)
	}
	if a.wapp == nil {
		return TrafficLightsDTO{}
	}
	name := "compose-" + composeToken
	if composeToken == outboxWindowToken {
		name = outboxWindowName
	}
	w, ok := a.wapp.Window.GetByName(name)
	if !ok {
		return TrafficLightsDTO{}
	}
	return measureTrafficLights(w)
}
