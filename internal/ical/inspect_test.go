package ical

import (
	"testing"
	"time"
)

func TestInspectCountsImportableEventsAndTasks(t *testing.T) {
	data := `BEGIN:VCALENDAR
VERSION:2.0
BEGIN:VEVENT
UID:event-1
DTSTART:20250401T090000Z
SUMMARY:Planning\, review
END:VEVENT
BEGIN:VTODO
UID:task-1
SUMMARY:Prepare notes
END:VTODO
END:VCALENDAR
`
	got, err := Inspect([]byte(data), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if got.Events != 1 || got.Tasks != 1 || len(got.Summaries) != 1 || got.Summaries[0] != "Planning, review" {
		t.Fatalf("inspection = %+v", got)
	}
}

func TestInspectAcceptsTaskOnlyCalendars(t *testing.T) {
	data := `BEGIN:VCALENDAR
VERSION:2.0
BEGIN:VTODO
UID:task-1
SUMMARY:Prepare notes
END:VTODO
END:VCALENDAR
`
	got, err := Inspect([]byte(data), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if got.Events != 0 || got.Tasks != 1 || len(got.Summaries) != 0 {
		t.Fatalf("inspection = %+v", got)
	}
}

func TestInspectParsesJSCalendar(t *testing.T) {
	got, err := Inspect([]byte(rfcGroup), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if got.Events != 1 || got.Tasks != 1 || len(got.Summaries) != 1 || got.Summaries[0] != "Some event" {
		t.Fatalf("inspection = %+v", got)
	}
}

func TestInspectRejectsMalformedCalendar(t *testing.T) {
	if _, err := Inspect([]byte("not a calendar"), time.UTC); err == nil {
		t.Fatal("Inspect accepted non-calendar data")
	}
}
