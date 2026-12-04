package garminsync

import "time"

const (
	// minWindowDays is the shortest sync window, so late uploads and edits
	// to the last couple of days are picked up.
	minWindowDays = 2
	// backfillMonths is how much history the first backfill and each
	// "fetch another year" add.
	backfillMonths = 12
	// chunkDays is the most days fetched, and saved as progress, at once.
	// With the extra day at each end a request covers 31 days, the most the
	// library fetches in one sleep request.
	chunkDays = 29
)

// Dates are calendar days held as midnight UTC, so that day arithmetic is
// never thrown off by daylight saving changes in the configured zone.

// dayOf returns the calendar day of t in loc.
func dayOf(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// parseDay reads a YYYY-MM-DD day.
func parseDay(s string) (time.Time, error) { return time.Parse(time.DateOnly, s) }

func formatDay(d time.Time) string { return d.Format(time.DateOnly) }

func addDays(d time.Time, n int) time.Time { return d.AddDate(0, 0, n) }

// windowStart returns the first day of the sync window: minWindowDays before
// today, or the day of the last successful sync if that is earlier.
func windowStart(today, lastSync time.Time, loc *time.Location) time.Time {
	since := int(today.Sub(dayOf(lastSync, loc)).Hours() / 24)
	return addDays(today, -max(minWindowDays, since))
}

// span is a range of whole days, both ends included.
type span struct{ from, to time.Time }

// request is the range asked of Garmin for s: one extra day at each end, to
// absorb time zone edge cases.
func (s span) request() (from, to time.Time) { return addDays(s.from, -1), addDays(s.to, 1) }

// nextChunk returns the chunk of at most chunkDays starting on from and
// ending no later than today.
func nextChunk(from, today time.Time) span {
	to := addDays(from, chunkDays-1)
	if to.After(today) {
		to = today
	}
	return span{from, to}
}

// earlierMark returns whichever "done to" mark is earlier; "" (not started)
// is the earliest.
func earlierMark(a, b string) string {
	if a == "" || b == "" {
		return ""
	}
	return min(a, b)
}
