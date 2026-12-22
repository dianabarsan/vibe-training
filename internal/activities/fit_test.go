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
		{Index: 1, DistanceM: 1000, DurationS: 356, AvgHR: 161, ElevGainM: sql.Null[float64]{V: 5, Valid: true}},
		{Index: 2, DistanceM: 678.8, DurationS: 244, AvgHR: 165, ElevGainM: sql.Null[float64]{V: 2, Valid: true}},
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
		{"too many records", fittest.ZipActivity(t, fittest.Activity{
			Laps:    []fittest.Lap{{DistanceM: 1000, TimerS: 300, AvgHR: 150, AscentM: 1}},
			Records: make([]fittest.Record, activities.MaxRecords+1),
		}), "more than 200000 records"},
		{"laps out of time order", fittest.ZipActivity(t, fittest.Activity{
			Laps: []fittest.Lap{
				{DistanceM: 400, TimerS: 100, AvgHR: 150, AscentM: 0},
				{DistanceM: 400, TimerS: 100, AvgHR: 150, AscentM: 0},
				{DistanceM: 400, TimerS: 100, AvgHR: 150, AscentM: 0, NoStart: true},
			},
			Records: steady(0, 300, 0, hrOf(150), flat),
		}), "laps out of time order"},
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

// steady returns one record a second from fromS to toS (excluded), at 4 m/s
// from startM, with hr and altitude from the given functions of the second.
func steady(fromS, toS int, startM float64, hr func(int) uint8, altitude func(int) float64) []fittest.Record {
	records := make([]fittest.Record, 0, toS-fromS)
	for at := fromS; at < toS; at++ {
		records = append(records, fittest.Record{AtS: at, DistanceM: startM + 4*float64(at-fromS), HR: hr(at), AltitudeM: altitude(at)})
	}
	return records
}

func flat(int) float64 { return 100 }

func hrOf(value uint8) func(int) uint8 { return func(int) uint8 { return value } }

// parse returns the splits of content, failing the test on an error.
func parse(t *testing.T, content fittest.Activity) []activities.Split {
	t.Helper()
	splits, err := activities.ParseLaps(fittest.ZipActivity(t, content))
	if err != nil {
		t.Fatalf("ParseLaps: %v", err)
	}
	return splits
}

func TestParseLapsCutsALapOver1000m(t *testing.T) {
	// 1600 m in 400 s: HR 150 in the first kilometre, 170/171 after it; the
	// road climbs 0.1 m a second from second 300.
	hr := func(at int) uint8 {
		if at < 250 {
			return 150
		}
		return 170 + uint8(at%2)
	}
	altitude := func(at int) float64 { return 100 + 0.1*math.Max(0, float64(at-300)) }
	splits := parse(t, fittest.Activity{
		Laps:    []fittest.Lap{{DistanceM: 1600, TimerS: 400, AvgHR: 160, AscentM: 9}},
		Records: steady(0, 400, 0, hr, altitude),
	})

	if len(splits) != 2 {
		t.Fatalf("got %d splits, want 2: %+v", len(splits), splits)
	}
	first, second := splits[0], splits[1]
	if first.Index != 1 || first.DistanceM != 1000 || first.DurationS != 250 || first.AvgHR != 150 || first.ElevGainM != (sql.Null[float64]{V: 0, Valid: true}) {
		t.Errorf("first kilometre = %+v, want index 1, 1000 m, 250 s, HR 150, climb 0", first)
	}
	if second.Index != 2 || second.DistanceM != 600 || second.DurationS != 150 || second.AvgHR != 171 {
		t.Errorf("rest = %+v, want index 2, 600 m, 150 s, HR 171 (170.5 rounded)", second)
	}
	if !second.ElevGainM.Valid || second.ElevGainM.V < 8 || second.ElevGainM.V > 10 {
		t.Errorf("rest climb = %+v, want about 9 m (the road rises 9.9 m)", second.ElevGainM)
	}
}

func TestParseLapsLeavesPausesOutOfAPiece(t *testing.T) {
	// 1200 m: 150 s running, the timer stopped from 150 to 180 s, 150 s more.
	records := append(steady(0, 150, 0, hrOf(150), flat), steady(180, 330, 600, hrOf(150), flat)...)
	splits := parse(t, fittest.Activity{
		Laps:    []fittest.Lap{{DistanceM: 1200, TimerS: 300, ElapsedS: 330, AvgHR: 150, AscentM: 0}},
		Records: records,
		Pauses:  []fittest.Pause{{FromS: 150, ToS: 180}},
	})

	if len(splits) != 2 || splits[0].DurationS != 250 || splits[1].DurationS != 50 || splits[1].DistanceM != 200 {
		t.Errorf("splits = %+v, want 1000 m in 250 s (the 30 s pause left out), then 200 m in 50 s", splits)
	}
}

func TestParseLapsJoinsAOneRecordEnd(t *testing.T) {
	// 2000.4 m: the record at 2000 m is alone in a third piece, so it joins
	// the second.
	splits := parse(t, fittest.Activity{
		Laps:    []fittest.Lap{{DistanceM: 2000.4, TimerS: 500.1, AvgHR: 150, AscentM: 0}},
		Records: steady(0, 501, 0, hrOf(150), flat),
	})

	if len(splits) != 2 || splits[0].DistanceM != 1000 || splits[0].DurationS != 250 ||
		math.Abs(splits[1].DistanceM-1000.4) > 1e-9 || math.Abs(splits[1].DurationS-250.1) > 1e-9 {
		t.Errorf("splits = %+v, want 1000 m in 250 s, then 1000.4 m in 250.1 s", splits)
	}
}

func TestParseLapsMakesNoPieceAtAnExactKilometreEnd(t *testing.T) {
	// 2000 m whose last record is at exactly 2000 m: no 1-second third piece.
	splits := parse(t, fittest.Activity{
		Laps:    []fittest.Lap{{DistanceM: 2000, TimerS: 500, AvgHR: 150, AscentM: 0}},
		Records: steady(0, 501, 0, hrOf(150), flat),
	})

	if len(splits) != 2 || splits[0].DistanceM != 1000 || splits[0].DurationS != 250 ||
		splits[1].DistanceM != 1000 || splits[1].DurationS != 250 {
		t.Errorf("splits = %+v, want 1000 m in 250 s twice", splits)
	}
}

func TestParseLapsKeepsTheWatchLap(t *testing.T) {
	watchLap := fittest.Lap{DistanceM: 1000.5, TimerS: 250.1, AvgHR: 155, AscentM: 3}
	want := activities.Split{Index: 1, DistanceM: 1000.5, DurationS: 250.1, AvgHR: 155, ElevGainM: sql.Null[float64]{V: 3, Valid: true}}
	noDistance := steady(0, 251, 0, hrOf(150), flat)
	noDistance[100].DistanceM = math.NaN()
	for _, test := range []struct {
		name    string
		records []fittest.Record
	}{
		{"one piece once the one-record end is joined", steady(0, 251, 0, hrOf(150), flat)},
		{"no records", nil},
		{"a record with no distance", noDistance},
	} {
		t.Run(test.name, func(t *testing.T) {
			splits := parse(t, fittest.Activity{Laps: []fittest.Lap{watchLap}, Records: test.records})
			if len(splits) != 1 || splits[0] != want {
				t.Errorf("splits = %+v, want the watch's lap %+v", splits, want)
			}
		})
	}
}

func TestParseLapsNumbersPiecesAcrossLaps(t *testing.T) {
	// A 500 m lap, then a 1200 m lap cut in two.
	records := append(steady(0, 125, 0, hrOf(140), flat), steady(125, 425, 500, hrOf(160), flat)...)
	splits := parse(t, fittest.Activity{
		Laps: []fittest.Lap{
			{DistanceM: 500, TimerS: 125, AvgHR: 141, AscentM: 1},
			{DistanceM: 1200, TimerS: 300, AvgHR: 160, AscentM: 0},
		},
		Records: records,
	})

	if len(splits) != 3 {
		t.Fatalf("got %d splits, want 3: %+v", len(splits), splits)
	}
	if splits[0].Index != 1 || splits[0].AvgHR != 141 || splits[0].DistanceM != 500 {
		t.Errorf("first = %+v, want the watch's 500 m lap (HR 141) as split 1", splits[0])
	}
	if splits[1].Index != 2 || splits[1].DistanceM != 1000 || splits[2].Index != 3 || splits[2].DistanceM != 200 {
		t.Errorf("pieces = %+v, %+v; want split 2 of 1000 m and split 3 of 200 m", splits[1], splits[2])
	}
}

func TestParseLapsMissingHRAndAltitude(t *testing.T) {
	records := steady(0, 300, 0, func(at int) uint8 {
		switch {
		case at >= 250:
			return 0xFF // no HR after the first kilometre
		case at%2 == 0:
			return 0xFF
		default:
			return 150
		}
	}, func(int) float64 { return math.NaN() })
	splits := parse(t, fittest.Activity{
		Laps:    []fittest.Lap{{DistanceM: 1200, TimerS: 300, AvgHR: 150, AscentM: 0}},
		Records: records,
	})

	if len(splits) != 2 {
		t.Fatalf("got %d splits, want 2: %+v", len(splits), splits)
	}
	if splits[0].AvgHR != 150 || splits[1].AvgHR != 0 {
		t.Errorf("HR = %v, %v; want 150 (records with no HR left out), then 0 (none)", splits[0].AvgHR, splits[1].AvgHR)
	}
	if splits[0].ElevGainM.Valid || splits[1].ElevGainM.Valid {
		t.Errorf("climb = %+v, %+v; want none (no altitude)", splits[0].ElevGainM, splits[1].ElevGainM)
	}
}
