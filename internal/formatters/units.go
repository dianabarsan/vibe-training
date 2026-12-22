// Package formatters turns raw values into the short text the model and the
// pages read: units (km, pace, h:mm:ss) and the one-line action of a tool
// call.
package formatters

import (
	"fmt"
	"math"
	"time"
)

const (
	metresPerKm      = 1000
	secondsPerMinute = 60
	secondsPerHour   = 3600
	GramsPerKg       = 1000
	MsPerSecond      = 1000
	CmPerMetre       = 100
	Percent          = 100
	// localTimeLayout is how built times reach the model: local, in Garmin's
	// own format, so they match the startTimeLocal text sent unchanged.
	localTimeLayout = "2006-01-02 15:04:05"
)

// Round2 keeps two decimals: Garmin's floats (3.299999952316284) cost tokens
// and carry no meaning past that.
func Round2(value float64) float64 {
	return math.Round(value*100) / 100
}

// Kilometres converts metres to km with two decimals.
func Kilometres(metres float64) float64 {
	return Round2(metres / metresPerKm)
}

// Pace converts a speed in m/s to "m:ss" per km. A standstill has no pace,
// so it gives nil (left out of the result).
func Pace(metresPerSecond float64) any {
	if metresPerSecond <= 0 {
		return nil
	}
	seconds := int(math.Round(metresPerKm / metresPerSecond))
	return fmt.Sprintf("%d:%02d", seconds/secondsPerMinute, seconds%secondsPerMinute)
}

// Clock formats seconds as "h:mm:ss", rounded to the second.
func Clock(seconds float64) string {
	total := int(math.Round(seconds))
	return fmt.Sprintf(
		"%d:%02d:%02d",
		total/secondsPerHour,
		total%secondsPerHour/secondsPerMinute,
		total%secondsPerMinute,
	)
}

// LocalTime formats a time as the model sees it, in its own zone.
func LocalTime(moment time.Time) string {
	return moment.Format(localTimeLayout)
}
