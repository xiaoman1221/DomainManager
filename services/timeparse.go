package services

import (
	"strings"
	"time"
)

// ParseLocalDate parses a YYYY-MM-DD date in the local timezone so the calendar
// day does not shift when it is later compared with local "now".
func ParseLocalDate(s string) (*time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	t, err := time.ParseInLocation("2006-01-02", s, time.Local)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// CalendarBeforeToday reports whether t's local calendar date is before today.
func CalendarBeforeToday(t time.Time) bool {
	y, m, d := t.In(time.Local).Date()
	ny, nm, nd := time.Now().In(time.Local).Date()
	day := time.Date(y, m, d, 0, 0, 0, 0, time.Local)
	today := time.Date(ny, nm, nd, 0, 0, 0, 0, time.Local)
	return day.Before(today)
}

// parseFirstTime returns the first successfully parsed time using the given
// layouts (nil when the input is blank or matches none of them).
// Layouts without an explicit timezone are parsed in time.Local so calendar
// dates do not shift backward by one day in west-of-UTC timezones.
func parseFirstTime(s string, layouts ...string) *time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	for _, layout := range layouts {
		var (
			t   time.Time
			err error
		)
		if strings.Contains(layout, "Z") || strings.Contains(layout, "-07") || strings.Contains(layout, "MST") {
			t, err = time.Parse(layout, s)
		} else {
			t, err = time.ParseInLocation(layout, s, time.Local)
		}
		if err == nil {
			return &t
		}
	}
	return nil
}
