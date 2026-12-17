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

// dayOf returns the calendar day of moment in location.
func dayOf(moment time.Time, location *time.Location) time.Time {
	year, month, dayOfMonth := moment.In(location).Date()
	return time.Date(year, month, dayOfMonth, 0, 0, 0, 0, time.UTC)
}

// parseDay reads a YYYY-MM-DD day.
func parseDay(value string) (time.Time, error) { return time.Parse(time.DateOnly, value) }

func formatDay(day time.Time) string { return day.Format(time.DateOnly) }

func addDays(day time.Time, count int) time.Time { return day.AddDate(0, 0, count) }

// windowStart returns the first day of the sync window: minWindowDays before
// today, or the day of the last successful sync if that is earlier.
func windowStart(today, lastSync time.Time, location *time.Location) time.Time {
	since := int(today.Sub(dayOf(lastSync, location)).Hours() / 24)
	return addDays(today, -max(minWindowDays, since))
}

// span is a range of whole days, both ends included.
type span struct{ from, to time.Time }

// request is the range asked of Garmin for chunk: one extra day at each end, to
// absorb time zone edge cases.
func (chunk span) request() (from, to time.Time) {
	return addDays(chunk.from, -1), addDays(chunk.to, 1)
}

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
func earlierMark(first, second string) string {
	if first == "" || second == "" {
		return ""
	}
	return min(first, second)
}

// setWindow sets the days the run fetches: from the earlier phase's first day
// to today. A corrupt mark leaves the window unset; the pass reports it.
func (run *syncRun) setWindow() {
	from := run.today
	for _, phase := range []*phase{run.activities, run.health} {
		first, err := run.firstDay(*phase.mark)
		if err != nil {
			return
		}
		if first.Before(from) {
			from = first
		}
	}
	run.fromDay, run.toDay = formatDay(from), formatDay(run.today)
}
