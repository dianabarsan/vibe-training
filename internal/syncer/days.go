// Package syncer copies the user's Garmin data into the database: each data
// type on its own, from the sync log, and history month by month from a date
// the user picks. See docs/designs/2026-12-18-syncer-package-design.md.
package syncer

import "time"

// dayOf returns moment's calendar day in location, as midnight UTC: a day
// value, not an instant.
func dayOf(moment time.Time, location *time.Location) time.Time {
	year, month, dayOfMonth := moment.In(location).Date()
	return time.Date(year, month, dayOfMonth, 0, 0, 0, 0, time.UTC)
}

// formatDay writes a day as YYYY-MM-DD.
func formatDay(day time.Time) string { return day.Format(time.DateOnly) }

// parseDay reads a YYYY-MM-DD day.
func parseDay(value string) (time.Time, error) { return time.Parse(time.DateOnly, value) }

// dayStart returns the instant of local midnight at the start of day.
func dayStart(day time.Time, location *time.Location) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, location)
}

// monthEnd returns the last day of day's month.
func monthEnd(day time.Time) time.Time {
	return time.Date(day.Year(), day.Month()+1, 0, 0, 0, 0, 0, time.UTC)
}
