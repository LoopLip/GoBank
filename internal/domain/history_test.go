package domain

import (
	"testing"
	"time"
)

func TestDayUTC(t *testing.T) {
	zone := time.FixedZone("UTC+3", 3*3600)
	midnight := time.Date(2028, 3, 1, 3, 0, 0, 0, zone)
	start, end := DayUTC(midnight.Add(-time.Microsecond))
	if start != time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC) || end != midnight.UTC() {
		t.Fatal(start, end)
	}
	next, until := DayUTC(midnight)
	if next != end || until != end.Add(24*time.Hour) {
		t.Fatal(next, until)
	}
}
