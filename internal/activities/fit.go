package activities

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"

	"github.com/muktihari/fit/decoder"
	"github.com/muktihari/fit/profile/basetype"
	"github.com/muktihari/fit/profile/mesgdef"
	"github.com/muktihari/fit/profile/typedef"
	"github.com/muktihari/fit/profile/untyped/mesgnum"
	"github.com/muktihari/fit/proto"
)

// MaxFITBytes is the largest unzipped FIT file read. A one-hour run is about
// 350 KB; the limit keeps a hostile ZIP from filling memory.
const MaxFITBytes = 32 << 20

// MaxLaps is the most laps read from one file. A 100 km run with 1 km laps
// has 100; the limit bounds memory for a hostile file.
const MaxLaps = 1000

// MaxRecords is the most per-second records and timer events read from one
// file: about 55 hours at one record a second. The limit bounds memory for a
// hostile file.
const MaxRecords = 200_000

// pieceMetres is the length a lap is cut at: a longer lap becomes one split
// per kilometre plus the rest.
const pieceMetres = 1000

// ParseLaps reads the FIT activity file inside zipped (the ZIP Garmin sends)
// and returns its laps as splits, in file order. A lap over pieceMetres is cut
// into kilometres computed from the file's per-second records (see cutLap).
// Only the file type, the laps, the records' time, distance, HR and altitude
// and the timer's stops and starts are kept while decoding, so memory stays
// bounded by MaxLaps and MaxRecords.
func ParseLaps(zipped []byte) ([]Split, error) {
	fit, err := unzipFIT(zipped)
	if err != nil {
		return nil, err
	}
	listener := &lapListener{}
	dec := decoder.New(bytes.NewReader(fit), decoder.WithMesgListener(listener), decoder.WithBroadcastOnly())
	if _, err := dec.Decode(); err != nil {
		return nil, fmt.Errorf("decode FIT: %w", err)
	}
	if !listener.isActivity {
		return nil, errors.New("decode FIT: not an activity file")
	}
	if listener.tooManyLaps {
		return nil, fmt.Errorf("decode FIT: more than %d laps", MaxLaps)
	}
	if listener.tooManyRecords {
		return nil, fmt.Errorf("decode FIT: more than %d records", MaxRecords)
	}
	if listener.outOfOrder {
		return nil, errors.New("decode FIT: laps out of time order")
	}
	return listener.splits(), nil
}

// fitLap is a lap as the watch wrote it: its start and its own totals.
type fitLap struct {
	startS int64 // Unix seconds
	totals Split
}

// record is the part of a per-second record the splits use. A missing
// distance or altitude is NaN; a missing HR is basetype.Uint8Invalid.
type record struct {
	atS       int64 // Unix seconds
	distanceM float64
	hr        uint8
	altitudeM float64
}

// timerEvent is a stop (stop true) or start of the timer.
type timerEvent struct {
	atS  int64 // Unix seconds
	stop bool
}

// lapListener keeps, from the decoded messages, whether the file is an
// activity, its laps, its records and its timer events.
type lapListener struct {
	isActivity     bool
	laps           []fitLap
	records        []record
	timer          []timerEvent
	tooManyLaps    bool
	tooManyRecords bool
	outOfOrder     bool // a lap starts before the one before it
}

// OnMesg reads one decoded message; mesg is only valid until it returns.
func (listener *lapListener) OnMesg(mesg proto.Message) {
	switch mesg.Num {
	case mesgnum.FileId:
		listener.isActivity = mesgdef.NewFileId(&mesg).Type == typedef.FileActivity
	case mesgnum.Lap:
		if len(listener.laps) == MaxLaps {
			listener.tooManyLaps = true
			return
		}
		lap := mesgdef.NewLap(&mesg)
		startS := lap.StartTime.Unix() // an invalid start time is far in the past
		if count := len(listener.laps); count > 0 && startS < listener.laps[count-1].startS {
			listener.outOfOrder = true
		}
		listener.laps = append(listener.laps, fitLap{startS: startS, totals: toSplit(lap)})
	case mesgnum.Record:
		if !listener.roomForOne() {
			return
		}
		rec := mesgdef.NewRecord(&mesg)
		listener.records = append(listener.records, record{
			atS:       rec.Timestamp.Unix(),
			distanceM: rec.DistanceScaled(),
			hr:        rec.HeartRate,
			altitudeM: rec.EnhancedAltitudeScaled(),
		})
	case mesgnum.Event:
		event := mesgdef.NewEvent(&mesg)
		if event.Event != typedef.EventTimer {
			return
		}
		stop := event.EventType == typedef.EventTypeStop || event.EventType == typedef.EventTypeStopAll
		if (stop || event.EventType == typedef.EventTypeStart) && listener.roomForOne() {
			listener.timer = append(listener.timer, timerEvent{atS: event.Timestamp.Unix(), stop: stop})
		}
	}
}

// roomForOne reports whether one more record or timer event fits under
// MaxRecords, marking the file as too big when it doesn't.
func (listener *lapListener) roomForOne() bool {
	if len(listener.records)+len(listener.timer) == MaxRecords {
		listener.tooManyRecords = true
		return false
	}
	return true
}

// splits returns the laps as splits, numbered from 1: a lap of pieceMetres
// or less as the watch wrote it, a longer one cut by cutLap.
func (listener *lapListener) splits() []Split {
	sort.SliceStable(listener.records, func(i, j int) bool { return listener.records[i].atS < listener.records[j].atS })
	climb := climbs(listener.records)
	var splits []Split
	for index, lap := range listener.laps {
		endS := int64(math.MaxInt64)
		if index+1 < len(listener.laps) {
			endS = listener.laps[index+1].startS
		}
		from := sort.Search(len(listener.records), func(i int) bool { return listener.records[i].atS >= lap.startS })
		to := sort.Search(len(listener.records), func(i int) bool { return listener.records[i].atS >= endS })
		splits = append(splits, cutLap(lap.totals, listener.records[from:to], climb[from:to], listener.timer)...)
	}
	for index := range splits {
		splits[index].Index = index + 1
	}
	return splits
}

// cutLap returns lap as one split per kilometre plus the rest, from its
// records (climb holds each record's running climb). A piece runs from its
// first record to the next piece's first record, minus the timer's stops;
// the last piece gets what is left of the lap's totals. A last piece of one
// record joins the piece before it. A lap of pieceMetres or less, one that
// would give a single piece, or one with a record lacking distance is
// returned as the watch wrote it.
func cutLap(lap Split, records []record, climb []float64, timer []timerEvent) []Split {
	if lap.DistanceM <= pieceMetres || len(records) == 0 {
		return []Split{lap}
	}
	var starts []int // index in records of each piece's first record
	for index, rec := range records {
		if math.IsNaN(rec.distanceM) {
			return []Split{lap}
		}
		piece := int(math.Floor((rec.distanceM - records[0].distanceM) / pieceMetres))
		if index == 0 || piece > int(math.Floor((records[index-1].distanceM-records[0].distanceM)/pieceMetres)) {
			starts = append(starts, index)
		}
	}
	if len(starts) > 1 && starts[len(starts)-1] == len(records)-1 {
		starts = starts[:len(starts)-1]
	}
	if len(starts) == 1 {
		return []Split{lap}
	}
	pieces := make([]Split, len(starts))
	rest := lap
	for index, from := range starts {
		to := len(records)
		if index+1 < len(starts) {
			to = starts[index+1]
		}
		climbTo := to // a piece's climb runs to the next piece's first record
		if index+1 < len(starts) {
			climbTo++
		}
		piece := summarise(records[from:to], climb[from:climbTo])
		if index+1 < len(starts) {
			piece.DistanceM = records[to].distanceM - records[from].distanceM
			piece.DurationS = float64(records[to].atS-records[from].atS) - stoppedS(timer, records[from].atS, records[to].atS)
			rest.DistanceM -= piece.DistanceM
			rest.DurationS -= piece.DurationS
		} else {
			piece.DistanceM, piece.DurationS = rest.DistanceM, rest.DurationS
		}
		pieces[index] = piece
	}
	return pieces
}

// summarise returns a piece's HR and climb: the mean HR of the records that
// have one (0 for none), and the climb across climb (none when no record has
// an altitude), both rounded like the watch's laps.
func summarise(records []record, climb []float64) Split {
	var piece Split
	var hrSum, hrCount float64
	for _, rec := range records {
		if rec.hr != basetype.Uint8Invalid {
			hrSum += float64(rec.hr)
			hrCount++
		}
		if !math.IsNaN(rec.altitudeM) {
			piece.ElevGainM.Valid = true
		}
	}
	if hrCount > 0 {
		piece.AvgHR = math.Round(hrSum / hrCount)
	}
	if piece.ElevGainM.Valid {
		piece.ElevGainM.V = math.Round(climb[len(climb)-1] - climb[0])
	}
	return piece
}

// stoppedS returns how many seconds of fromS to toS the timer was stopped.
func stoppedS(timer []timerEvent, fromS, toS int64) float64 {
	var stopped int64
	stopAt := int64(-1) // -1: the timer is running
	for _, event := range timer {
		switch {
		case event.stop && stopAt < 0:
			stopAt = event.atS
		case !event.stop && stopAt >= 0:
			stopped += overlap(stopAt, event.atS, fromS, toS)
			stopAt = -1
		}
	}
	if stopAt >= 0 {
		stopped += overlap(stopAt, math.MaxInt64, fromS, toS)
	}
	return float64(stopped)
}

// overlap returns how many seconds a to b and from to to share.
func overlap(a, b, from, to int64) int64 {
	return max(0, min(b, to)-max(a, from))
}

// climbSmoothing is how many records either side each altitude is averaged
// with before counting climb.
const climbSmoothing = 5

// climbMetres is the rise above the lowest altitude since the last counted
// rise that counts as climb.
const climbMetres = 1.0

// climbs returns the running climb at each record: altitudes averaged with
// climbSmoothing records either side, then each rise of climbMetres or more
// above the lowest point since the last counted rise. It is the method
// closest to the watch's laps on the 2026-12-16 file; the watch's own can't
// be matched. A record without altitude keeps the climb so far.
func climbs(records []record) []float64 {
	var altitudes []float64 // the altitudes present, in order
	for _, rec := range records {
		if !math.IsNaN(rec.altitudeM) {
			altitudes = append(altitudes, rec.altitudeM)
		}
	}
	running := make([]float64, len(records))
	var total, low float64
	next := 0 // index in altitudes of the next record with one
	for index, rec := range records {
		if math.IsNaN(rec.altitudeM) {
			running[index] = total
			continue
		}
		smoothed := mean(altitudes[max(0, next-climbSmoothing):min(len(altitudes), next+climbSmoothing+1)])
		switch {
		case next == 0 || smoothed < low:
			low = smoothed
		case smoothed-low >= climbMetres:
			total += smoothed - low
			low = smoothed
		}
		next++
		running[index] = total
	}
	return running
}

func mean(values []float64) float64 {
	var sum float64
	for _, value := range values {
		sum += value
	}
	return sum / float64(len(values))
}

// unzipFIT returns the one .fit entry of zipped, refusing one larger than
// MaxFITBytes.
func unzipFIT(zipped []byte) ([]byte, error) {
	reader, err := zip.NewReader(bytes.NewReader(zipped), int64(len(zipped)))
	if err != nil {
		return nil, fmt.Errorf("read FIT zip: %w", err)
	}
	var entry *zip.File
	for _, file := range reader.File {
		if !strings.HasSuffix(strings.ToLower(file.Name), ".fit") {
			continue
		}
		if entry != nil {
			return nil, errors.New("read FIT zip: more than one .fit file")
		}
		entry = file
	}
	if entry == nil {
		return nil, errors.New("read FIT zip: no .fit file")
	}
	opened, err := entry.Open()
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", entry.Name, err)
	}
	defer opened.Close()
	fit, err := io.ReadAll(io.LimitReader(opened, MaxFITBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", entry.Name, err)
	}
	if len(fit) > MaxFITBytes {
		return nil, fmt.Errorf("read %s: larger than %d bytes", entry.Name, MaxFITBytes)
	}
	return fit, nil
}

// toSplit returns the watch's totals of lap; a FIT invalid value becomes 0
// (or no elevation).
func toSplit(lap *mesgdef.Lap) Split {
	split := Split{
		DistanceM: validOrZero(lap.TotalDistanceScaled()),
		DurationS: validOrZero(lap.TotalTimerTimeScaled()),
	}
	if lap.AvgHeartRate != basetype.Uint8Invalid {
		split.AvgHR = float64(lap.AvgHeartRate)
	}
	if lap.TotalAscent != basetype.Uint16Invalid {
		split.ElevGainM.V = float64(lap.TotalAscent)
		split.ElevGainM.Valid = true
	}
	return split
}

// validOrZero returns value, or 0 for the NaN the library returns for an
// invalid field.
func validOrZero(value float64) float64 {
	if math.IsNaN(value) {
		return 0
	}
	return value
}
