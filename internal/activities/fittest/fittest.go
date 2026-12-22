// Package fittest builds FIT files for tests: a test-only helper, never
// imported by the app.
package fittest

import (
	"archive/zip"
	"bytes"
	"math"
	"testing"
	"time"

	"github.com/muktihari/fit/encoder"
	"github.com/muktihari/fit/profile/filedef"
	"github.com/muktihari/fit/profile/mesgdef"
	"github.com/muktihari/fit/profile/typedef"
	"github.com/muktihari/fit/proto"
)

// start is the time of every test file's first lap.
var start = time.Date(2026, 12, 16, 8, 39, 49, 0, time.UTC)

// Lap is one lap of a test FIT activity file.
type Lap struct {
	DistanceM float64 // TotalDistance; NaN writes the FIT invalid value
	TimerS    float64 // TotalTimerTime; NaN writes the FIT invalid value
	AvgHR     uint8   // 0xFF is FIT's invalid value
	AscentM   uint16  // 0xFFFF is FIT's invalid value
}

// Zip returns a ZIP holding one "1_ACTIVITY.fit" activity file with laps, as
// Garmin sends it.
func Zip(t testing.TB, laps ...Lap) []byte {
	t.Helper()
	activity := filedef.NewActivity()
	activity.FileId.SetTimeCreated(start)
	at := start
	for _, lap := range laps {
		end := at
		if !math.IsNaN(lap.TimerS) {
			end = at.Add(time.Duration(lap.TimerS * float64(time.Second)))
		}
		activity.Laps = append(activity.Laps, mesgdef.NewLap(nil).
			SetStartTime(at).
			SetTimestamp(end).
			SetTotalDistanceScaled(lap.DistanceM).
			SetTotalTimerTimeScaled(lap.TimerS).
			SetAvgHeartRate(lap.AvgHR).
			SetTotalAscent(lap.AscentM))
		at = end
	}
	fit := activity.ToFIT(nil)
	return zipped(t, "1_ACTIVITY.fit", encode(t, &fit))
}

// Course returns a FIT course file: a valid FIT file that is not an activity.
func Course(t testing.TB) []byte {
	t.Helper()
	course := filedef.NewCourse()
	course.FileId.SetType(typedef.FileCourse).SetTimeCreated(start)
	fit := course.ToFIT(nil)
	return encode(t, &fit)
}

func encode(t testing.TB, fit *proto.FIT) []byte {
	t.Helper()
	var buffer bytes.Buffer
	if err := encoder.New(&buffer).Encode(fit); err != nil {
		t.Fatalf("encode FIT: %v", err)
	}
	return buffer.Bytes()
}

func zipped(t testing.TB, name string, content []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	entry, err := writer.Create(name)
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	if _, err := entry.Write(content); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buffer.Bytes()
}
