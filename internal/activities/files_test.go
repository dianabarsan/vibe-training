package activities_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/activities/fittest"
)

func TestFetchFile(t *testing.T) {
	fake := newFakeGarmin(t)
	zipped := fittest.Zip(t, fittest.Lap{DistanceM: 1000, TimerS: 300, AvgHR: 150, AscentM: 1})
	fake.files[7] = zipped

	got, err := activities.FetchFile(t.Context(), fake, 7)

	if err != nil || !bytes.Equal(got, zipped) {
		t.Errorf("FetchFile = %d bytes, %v; want the %d bytes Garmin sent", len(got), err, len(zipped))
	}
	if len(fake.calls) != 1 || fake.calls[0] != (call{Method: mDownload, ID: 7}) {
		t.Errorf("calls = %+v, want one download of 7", fake.calls)
	}
}

func TestFetchFileReturnsGarminError(t *testing.T) {
	fake := newFakeGarmin(t)
	garminErr := errors.New("HTTP 500")
	fake.setHook(func(context.Context, call) error { return garminErr })

	if _, err := activities.FetchFile(t.Context(), fake, 7); !errors.Is(err, garminErr) {
		t.Errorf("FetchFile error = %v, want %v", err, garminErr)
	}
}

func TestFetchFileTooLarge(t *testing.T) {
	fake := newFakeGarmin(t)
	fake.files[7] = make([]byte, activities.MaxFITBytes+1)

	_, err := activities.FetchFile(t.Context(), fake, 7)

	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("FetchFile error = %v, want larger than the limit", err)
	}
}

func TestFetchFileAtTheLimit(t *testing.T) {
	fake := newFakeGarmin(t)
	fake.files[7] = make([]byte, activities.MaxFITBytes)

	if got, err := activities.FetchFile(t.Context(), fake, 7); err != nil || len(got) != activities.MaxFITBytes {
		t.Errorf("FetchFile = %d bytes, %v; want %d, nil", len(got), err, activities.MaxFITBytes)
	}
}

func TestNeedsFile(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	mustUpsert(t, database, run(1, "2026-12-16")) // never processed
	mustUpsert(t, database, run(2, "2026-12-17")) // a file read into no splits
	mustUpsert(t, database, run(3, "2026-12-18")) // splits, no file
	mustUpsert(t, database, run(5, "2026-12-20")) // a file kept from before an edit
	strength := run(4, "2026-12-19")
	strength.TypeKey = "strength_training"
	mustUpsert(t, database, strength)
	if err := activities.StoreFile(ctx, database, 2, []byte("zip"), time.Now()); err != nil {
		t.Fatalf("StoreFile: %v", err)
	}
	if err := activities.ReplaceSplits(ctx, database, 2, nil); err != nil {
		t.Fatalf("ReplaceSplits(none): %v", err)
	}
	if err := activities.ReplaceSplits(ctx, database, 3, testSplits); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	if err := activities.StoreFile(ctx, database, 5, []byte("zip"), time.Now()); err != nil {
		t.Fatalf("StoreFile: %v", err)
	}

	for id, want := range map[int64]bool{1: true, 2: false, 3: false, 4: false, 5: true, 99: false} {
		if got, err := activities.NeedsFile(ctx, database, id); err != nil || got != want {
			t.Errorf("NeedsFile(%d) = %v, %v; want %v", id, got, err, want)
		}
	}
	breakDatabase(t, database)
	if _, err := activities.NeedsFile(ctx, database, 1); err == nil {
		t.Error("NeedsFile succeeded on a broken database")
	}
}
