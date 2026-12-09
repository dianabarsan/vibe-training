package chat

import (
	"fmt"
	"math"
	"time"
)

const (
	metresPerKm      = 1000
	secondsPerMinute = 60
	secondsPerHour   = 3600
	gramsPerKg       = 1000
	msPerSecond      = 1000
	cmPerMetre       = 100
	percent          = 100
	// localTimeLayout is how built times reach the model: local, in Garmin's
	// own format, so they match the startTimeLocal text sent unchanged.
	localTimeLayout = "2006-01-02 15:04:05"
)

// round2 keeps two decimals: Garmin's floats (3.299999952316284) cost tokens
// and carry no meaning past that.
func round2(value float64) float64 {
	return math.Round(value*100) / 100
}

// kilometres converts metres to km with two decimals.
func kilometres(metres float64) float64 {
	return round2(metres / metresPerKm)
}

// pace converts a speed in m/s to "m:ss" per km. A standstill has no pace,
// so it gives nil (left out of the result).
func pace(metresPerSecond float64) any {
	if metresPerSecond <= 0 {
		return nil
	}
	seconds := int(math.Round(metresPerKm / metresPerSecond))
	return fmt.Sprintf("%d:%02d", seconds/secondsPerMinute, seconds%secondsPerMinute)
}

// clock formats seconds as "h:mm:ss", rounded to the second.
func clock(seconds float64) string {
	total := int(math.Round(seconds))
	return fmt.Sprintf("%d:%02d:%02d", total/secondsPerHour, total%secondsPerHour/secondsPerMinute,
		total%secondsPerMinute)
}

// sleepClock formats seconds as "h:mm", rounded to the minute.
func sleepClock(seconds float64) string {
	minutes := int(math.Round(seconds / secondsPerMinute))
	return fmt.Sprintf("%d:%02d", minutes/secondsPerMinute, minutes%secondsPerMinute)
}

// localTime formats a time as the model sees it, in its own zone.
func localTime(moment time.Time) string {
	return moment.Format(localTimeLayout)
}
