package activities_test

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"math"
	"strings"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/activities/fittest"
)

func TestParseLaps(t *testing.T) {
	zipped := fittest.Zip(t,
		fittest.Lap{DistanceM: 1000, TimerS: 356, AvgHR: 161, AscentM: 5},
		fittest.Lap{DistanceM: 678.8, TimerS: 244, AvgHR: 165, AscentM: 2},
	)

	splits, err := activities.ParseLaps(zipped)
	if err != nil {
		t.Fatalf("ParseLaps: %v", err)
	}

	want := []activities.Split{
		{Index: 1, DistanceM: 1000, DurationS: 356, AvgHR: 161, ElevGainM: sql.Null[float64]{V: 5, Valid: true}, Partial: false},
		{Index: 2, DistanceM: 678.8, DurationS: 244, AvgHR: 165, ElevGainM: sql.Null[float64]{V: 2, Valid: true}, Partial: true},
	}
	if len(splits) != len(want) {
		t.Fatalf("got %d splits, want %d: %+v", len(splits), len(want), splits)
	}
	for index := range want {
		if splits[index] != want[index] {
			t.Errorf("split %d = %+v, want %+v", index+1, splits[index], want[index])
		}
	}
}

func TestParseLapsInvalidFields(t *testing.T) {
	zipped := fittest.Zip(t, fittest.Lap{DistanceM: math.NaN(), TimerS: math.NaN(), AvgHR: 0xFF, AscentM: 0xFFFF})

	splits, err := activities.ParseLaps(zipped)
	if err != nil {
		t.Fatalf("ParseLaps: %v", err)
	}

	if len(splits) != 1 {
		t.Fatalf("got %d splits, want 1", len(splits))
	}
	got := splits[0]
	if got.DistanceM != 0 || got.AvgHR != 0 || got.ElevGainM.Valid || got.DurationS != 0 {
		t.Errorf("split = %+v, want distance 0, HR 0, no elevation, 0 s", got)
	}
}

func TestParseLapsNoLaps(t *testing.T) {
	splits, err := activities.ParseLaps(fittest.Zip(t))
	if err != nil || len(splits) != 0 {
		t.Errorf("ParseLaps = %+v, %v; want no splits, no error", splits, err)
	}
}

// zipOf returns a ZIP holding the named entries.
func zipOf(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, content := range entries {
		entry, err := writer.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		if _, err := entry.Write(content); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buffer.Bytes()
}

// fitOf returns the FIT file inside a fittest ZIP.
func fitOf(t *testing.T, zipped []byte) []byte {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(zipped), int64(len(zipped)))
	if err != nil {
		t.Fatalf("read zip: %v", err)
	}
	entry, err := reader.File[0].Open()
	if err != nil {
		t.Fatalf("open entry: %v", err)
	}
	defer entry.Close()
	var buffer bytes.Buffer
	if _, err := buffer.ReadFrom(entry); err != nil {
		t.Fatalf("read entry: %v", err)
	}
	return buffer.Bytes()
}

func TestParseLapsRejects(t *testing.T) {
	fit := fitOf(t, fittest.Zip(t, fittest.Lap{DistanceM: 1000, TimerS: 300, AvgHR: 150, AscentM: 1}))
	for _, test := range []struct {
		name    string
		zipped  []byte
		wantErr string
	}{
		{"not a zip", []byte("not a zip"), "read FIT zip"},
		{"no fit entry", zipOf(t, map[string][]byte{"readme.txt": []byte("hi")}), "no .fit file"},
		{"two fit entries", zipOf(t, map[string][]byte{"1_ACTIVITY.fit": fit, "2_ACTIVITY.fit": fit}), "more than one .fit file"},
		{"too big", zipOf(t, map[string][]byte{"1_ACTIVITY.fit": make([]byte, activities.MaxFITBytes+1)}), "larger than"},
		{"truncated", zipOf(t, map[string][]byte{"1_ACTIVITY.fit": fit[:len(fit)/2]}), "decode FIT"},
		{"not an activity", zipOf(t, map[string][]byte{"1_COURSE.fit": fittest.Course(t)}), "not an activity file"},
		{"too many laps", fittest.Zip(t, manyLaps(activities.MaxLaps+1)...), "more than 1000 laps"},
	} {
		t.Run(test.name, func(t *testing.T) {
			splits, err := activities.ParseLaps(test.zipped)
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Errorf("ParseLaps = %+v, %v; want an error containing %q", splits, err, test.wantErr)
			}
		})
	}
}

// manyLaps returns count 1 km laps.
func manyLaps(count int) []fittest.Lap {
	laps := make([]fittest.Lap, count)
	for index := range laps {
		laps[index] = fittest.Lap{DistanceM: 1000, TimerS: 300, AvgHR: 150, AscentM: 1}
	}
	return laps
}

func TestParseLapsAtTheLapLimit(t *testing.T) {
	splits, err := activities.ParseLaps(fittest.Zip(t, manyLaps(activities.MaxLaps)...))
	if err != nil || len(splits) != activities.MaxLaps {
		t.Errorf("ParseLaps = %d splits, %v; want %d, nil", len(splits), err, activities.MaxLaps)
	}
}
