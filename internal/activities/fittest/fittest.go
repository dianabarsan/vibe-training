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
	ElapsedS  float64 // time to the next lap's start; 0 means TimerS
	NoStart   bool    // writes the FIT invalid value as the lap's start time
}

// Record is one per-second record of a test FIT activity file.
type Record struct {
	AtS       int     // seconds after the first lap's start
	DistanceM float64 // NaN writes the FIT invalid value
	HR        uint8   // 0xFF is FIT's invalid value
	AltitudeM float64 // enhanced altitude; NaN writes the FIT invalid value
}

// Pause is a stop of the timer, FromS to ToS seconds after the first lap's
// start.
type Pause struct {
	FromS, ToS int
}

// Activity is the content of a test FIT activity file.
type Activity struct {
	Laps    []Lap
	Records []Record
	Pauses  []Pause
}

// Zip returns a ZIP holding one "1_ACTIVITY.fit" activity file with laps, as
// Garmin sends it.
func Zip(t testing.TB, laps ...Lap) []byte {
	t.Helper()
	return ZipActivity(t, Activity{Laps: laps})
}

// ZipActivity returns a ZIP holding one "1_ACTIVITY.fit" activity file with
// the laps, records and timer pauses of content.
func ZipActivity(t testing.TB, content Activity) []byte {
	t.Helper()
	activity := filedef.NewActivity()
	activity.FileId.SetTimeCreated(start)
	at := start
	for _, lap := range content.Laps {
		elapsed := lap.ElapsedS
		if elapsed == 0 && !math.IsNaN(lap.TimerS) {
			elapsed = lap.TimerS
		}
		end := at.Add(time.Duration(elapsed * float64(time.Second)))
		lapStart := at
		if lap.NoStart {
			lapStart = time.Time{}
		}
		activity.Laps = append(activity.Laps, mesgdef.NewLap(nil).
			SetStartTime(lapStart).
			SetTimestamp(end).
			SetTotalDistanceScaled(lap.DistanceM).
			SetTotalTimerTimeScaled(lap.TimerS).
			SetTotalElapsedTimeScaled(elapsed).
			SetAvgHeartRate(lap.AvgHR).
			SetTotalAscent(lap.AscentM))
		at = end
	}
	for _, record := range content.Records {
		activity.Records = append(activity.Records, mesgdef.NewRecord(nil).
			SetTimestamp(start.Add(time.Duration(record.AtS)*time.Second)).
			SetDistanceScaled(record.DistanceM).
			SetHeartRate(record.HR).
			SetEnhancedAltitudeScaled(record.AltitudeM))
	}
	for _, pause := range content.Pauses {
		activity.Events = append(activity.Events,
			timerEvent(pause.FromS, typedef.EventTypeStopAll),
			timerEvent(pause.ToS, typedef.EventTypeStart))
	}
	fit := activity.ToFIT(nil)
	return zipped(t, "1_ACTIVITY.fit", encode(t, &fit))
}

func timerEvent(atS int, eventType typedef.EventType) *mesgdef.Event {
	return mesgdef.NewEvent(nil).
		SetTimestamp(start.Add(time.Duration(atS) * time.Second)).
		SetEvent(typedef.EventTimer).
		SetEventType(eventType)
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
