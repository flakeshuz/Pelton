package ical

import (
	"bytes"
	"errors"
	"time"
)

// Inspection summarizes the events and tasks an import can use.
type Inspection struct {
	Events    int
	Summaries []string
	Tasks     int
}

// Inspect parses iCalendar or JSCalendar data and returns the importable event
// count, up to five event summaries, and task count.
func Inspect(data []byte, local *time.Location) (Inspection, error) {
	var (
		cal *Component
		err error
	)
	if IsJSCalendar(data) {
		cal, _, err = FromJSCalendar(data, local)
	} else {
		cal, err = ParseCalendar(bytes.NewReader(data))
	}
	if err != nil {
		return Inspection{}, err
	}

	inspection := Inspection{Summaries: []string{}, Tasks: len(SplitTodos(cal, local))}
	objects, err := Split(cal, local)
	if err != nil && !(errors.Is(err, ErrNoEvent) && inspection.Tasks > 0) {
		return Inspection{}, err
	}
	for _, object := range objects {
		event := object.First()
		if object.UID() == "" || event == nil || event.Start.IsZero() {
			continue
		}
		inspection.Events++
		if len(inspection.Summaries) < 5 {
			inspection.Summaries = append(inspection.Summaries, event.Summary)
		}
	}
	return inspection, nil
}
