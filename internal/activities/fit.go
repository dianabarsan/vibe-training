package activities

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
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

// partialMetres is the lap length below which a split is marked partial.
const partialMetres = 1000

// ParseLaps reads the FIT activity file inside zipped (the ZIP Garmin sends)
// and returns its laps as splits, in file order. Only the file type and the
// laps are kept while decoding, so memory stays bounded by MaxLaps.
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
	if listener.tooMany {
		return nil, fmt.Errorf("decode FIT: more than %d laps", MaxLaps)
	}
	return listener.splits, nil
}

// lapListener keeps, from the decoded messages, whether the file is an
// activity and its laps as splits.
type lapListener struct {
	isActivity bool
	splits     []Split
	tooMany    bool
}

// OnMesg reads one decoded message; mesg is only valid until it returns.
func (listener *lapListener) OnMesg(mesg proto.Message) {
	switch mesg.Num {
	case mesgnum.FileId:
		listener.isActivity = mesgdef.NewFileId(&mesg).Type == typedef.FileActivity
	case mesgnum.Lap:
		if len(listener.splits) == MaxLaps {
			listener.tooMany = true
			return
		}
		listener.splits = append(listener.splits, toSplit(len(listener.splits)+1, mesgdef.NewLap(&mesg)))
	}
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

// toSplit turns lap into split number index; a FIT invalid value becomes 0
// (or no elevation).
func toSplit(index int, lap *mesgdef.Lap) Split {
	split := Split{
		Index:     index,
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
	split.Partial = split.DistanceM < partialMetres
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
