package syncer

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"
	"github.com/dianabarsan/garmin-training/garmin-connect/auth"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/activities/fittest"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/health"
)

// newTestRun returns a run on a fresh database and fake Garmin, linked to a
// sync that has just started.
func newTestRun(t *testing.T) (*run, *fakeGarmin) {
	t.Helper()
	database := openTestDB(t)
	fake := newFakeGarmin(t)
	now := localTime(t, "2026-12-18", "08:00")
	id, err := startSync(t.Context(), database, "app_open", true, now, itemTypes)
	if err != nil {
		t.Fatalf("startSync: %v", err)
	}
	return &run{
		database: database,
		garmin:   fake,
		location: testZone(),
		log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		now:      func() time.Time { return now },
		syncID:   id,
	}, fake
}

// run5k is a 5 km run on 2026-12-18.
func run5k(id int64) fakeActivity {
	return fakeActivity{ID: id, TypeKey: "running", Day: "2026-12-18", DistanceM: 5000, DurationS: 1500}
}

// storedSplits returns activity 1's stored splits.
func storedSplits(t *testing.T, database *db.DB) []activities.Split {
	t.Helper()
	splits, err := activities.GetSplits(t.Context(), database, 1)
	if err != nil {
		t.Fatalf("GetSplits(1): %v", err)
	}
	return splits
}

// syncErrors returns the code and detail of every errors row, oldest first.
func syncErrors(t *testing.T, database *db.DB) []struct {
	code   string
	linkID int64
	detail syncErrorDetail
} {
	t.Helper()
	rows, err := database.SQL().QueryContext(t.Context(), `SELECT code, link_id, detail FROM errors WHERE type = 'sync' ORDER BY id`)
	type row = struct {
		code   string
		linkID int64
		detail syncErrorDetail
	}
	out, err := db.ScanAll(rows, err, func(rows *sql.Rows) (got row, err error) {
		var detail string
		if err := rows.Scan(&got.code, &got.linkID, &detail); err != nil {
			return got, err
		}
		if detail == "" { // an interrupted sync has no detail
			return got, nil
		}
		return got, json.Unmarshal([]byte(detail), &got.detail)
	})
	if err != nil {
		t.Fatalf("read errors: %v", err)
	}
	return out
}

// Garmin removed the activity details endpoint, so the sync fetches no
// splits until they come from the activity file (owner, 2026-12-18).
// storedFileCount returns how many activity_files rows activity id has.
func storedFileCount(t *testing.T, database *db.DB, id int64) int {
	t.Helper()
	var count int
	if err := database.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM activity_files WHERE activity_id = ?`, id).Scan(&count); err != nil {
		t.Fatalf("count activity_files: %v", err)
	}
	return count
}

// storedFile returns activity 1's stored file.
func storedFile(t *testing.T, database *db.DB) []byte {
	t.Helper()
	var file []byte
	if err := database.SQL().QueryRowContext(t.Context(), `SELECT file FROM activity_files WHERE activity_id = 1`).Scan(&file); err != nil {
		t.Fatalf("read activity_files: %v", err)
	}
	return file
}

// syncDay runs fetchActivities for 2026-12-18 without deleting.
func syncDay(t *testing.T, syncRun *run) error {
	t.Helper()
	day := mustDay(t, "2026-12-18")
	return syncRun.fetchActivities(t.Context(), day, day, false)
}

func TestFetchActivitiesStoresFileAndSplits(t *testing.T) {
	syncRun, fake := newTestRun(t)
	fake.addActivity(run5k(1))
	laps := fittest.Zip(t,
		fittest.Lap{DistanceM: 1000, TimerS: 300, AvgHR: 150, AscentM: 3},
		fittest.Lap{DistanceM: 500, TimerS: 160, AvgHR: 160, AscentM: 1},
	)
	fake.setFile(laps)

	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("fetchActivities: %v", err)
	}

	if got := fake.callsOf("Download"); len(got) != 1 || got[0].ID != 1 {
		t.Errorf("Download calls = %+v, want one for 1", got)
	}
	if got := storedFile(t, syncRun.database); !bytes.Equal(got, laps) {
		t.Errorf("stored file = %d bytes, want the %d downloaded", len(got), len(laps))
	}
	splits := storedSplits(t, syncRun.database)
	if len(splits) != 2 || splits[0].DistanceM != 1000 || splits[1].DistanceM != 500 {
		t.Errorf("splits = %+v, want the two laps (1000 m, 500 m)", splits)
	}
}

func TestFetchActivitiesSkipsStoredRun(t *testing.T) {
	syncRun, fake := newTestRun(t)
	fake.addActivity(run5k(1))

	for range 2 {
		if err := syncDay(t, syncRun); err != nil {
			t.Fatalf("fetchActivities: %v", err)
		}
	}

	if got := len(fake.callsOf("Download")); got != 1 {
		t.Errorf("Download called %d times, want 1", got)
	}
}

func TestFetchActivitiesRedownloadsChangedRun(t *testing.T) {
	syncRun, fake := newTestRun(t)
	edited := run5k(1)
	fake.addActivity(edited)
	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("first fetchActivities: %v", err)
	}
	newFile := fittest.Zip(t, fittest.Lap{DistanceM: 800, TimerS: 240, AvgHR: 140, AscentM: 2})
	fake.setFile(newFile)
	edited.DistanceM = 5200
	fake.addActivity(edited)

	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("second fetchActivities: %v", err)
	}

	if got := len(fake.callsOf("Download")); got != 2 {
		t.Errorf("Download called %d times, want 2", got)
	}
	if got := storedFile(t, syncRun.database); !bytes.Equal(got, newFile) {
		t.Error("stored file was not replaced by the new download")
	}
	if splits := storedSplits(t, syncRun.database); len(splits) != 1 || splits[0].DistanceM != 800 {
		t.Errorf("splits = %+v, want the new file's one lap", splits)
	}
}

func TestFetchActivitiesRetriesFailedRedownload(t *testing.T) {
	syncRun, fake := newTestRun(t)
	edited := run5k(1)
	fake.addActivity(edited)
	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("first fetchActivities: %v", err)
	}
	edited.DistanceM = 5200
	fake.addActivity(edited)
	fake.setHook(func(_ context.Context, made call) error {
		if made.Method == "Download" {
			return garminconnect.ErrRateLimited
		}
		return nil
	})
	if err := syncDay(t, syncRun); !errors.Is(err, errThrottled) {
		t.Fatalf("second fetchActivities = %v, want errThrottled", err)
	}
	newFile := fittest.Zip(t, fittest.Lap{DistanceM: 800, TimerS: 240, AvgHR: 140, AscentM: 2})
	fake.setFile(newFile)
	fake.setHook(nil)

	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("third fetchActivities: %v", err)
	}

	if got := len(fake.callsOf("Download")); got != 3 {
		t.Errorf("Download called %d times, want 3 (the failed re-download retried)", got)
	}
	if got := storedFile(t, syncRun.database); !bytes.Equal(got, newFile) {
		t.Error("stored file was not replaced by the retried download")
	}
}

func TestFetchActivitiesKeepsOldSplitRuns(t *testing.T) {
	syncRun, fake := newTestRun(t)
	fake.addActivity(run5k(1))
	list, err := activities.FetchActivities(t.Context(), fake, syncRun.location, mustDay(t, "2026-12-18"), mustDay(t, "2026-12-18"))
	if err != nil || len(list) != 1 {
		t.Fatalf("FetchActivities = %d, %v", len(list), err)
	}
	if _, err := activities.Upsert(t.Context(), syncRun.database, list[0]); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	if err := activities.ReplaceSplits(t.Context(), syncRun.database, 1, []activities.Split{{Index: 1, DistanceM: 1000, DurationS: 300}}); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}

	fake.calls = nil
	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("fetchActivities: %v", err)
	}

	if got := len(fake.callsOf("Download")); got != 0 {
		t.Errorf("Download called %d times, want 0 for a run with old splits", got)
	}
}

// fileIsNull reports whether activity id has a stored row with a NULL file
// (Garmin rejected the download).
func fileIsNull(t *testing.T, database *db.DB, id int64) bool {
	t.Helper()
	var isNull bool
	err := database.SQL().QueryRowContext(t.Context(), `SELECT file IS NULL FROM activity_files WHERE activity_id = ?`, id).Scan(&isNull)
	if errors.Is(err, sql.ErrNoRows) {
		return false
	}
	if err != nil {
		t.Fatalf("read activity_files: %v", err)
	}
	return isNull
}

func TestFetchActivitiesRejectedDownload(t *testing.T) {
	syncRun, fake := newTestRun(t)
	fake.addActivity(run5k(1))
	fake.setHook(func(_ context.Context, made call) error {
		if made.Method == "Download" {
			return errors.New("HTTP 404")
		}
		return nil
	})

	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("fetchActivities = %v, want nil (a rejected download doesn't fail the type)", err)
	}

	if !fileIsNull(t, syncRun.database, 1) {
		t.Error("want a row with a NULL file")
	}
	if got := storedSplits(t, syncRun.database); len(got) != 0 {
		t.Errorf("splits = %+v, want none", got)
	}
	if got := syncErrors(t, syncRun.database); len(got) != 1 || got[0].code != codeFailed || got[0].detail.ActivityID != 1 {
		t.Errorf("errors = %+v, want one failed row for activity 1", got)
	}
	fake.setHook(nil)
	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("second fetchActivities: %v", err)
	}
	if got := len(fake.callsOf("Download")); got != 1 {
		t.Errorf("Download called %d times, want 1 (a rejected run isn't downloaded again)", got)
	}
}

func TestFetchActivitiesTooLargeFileIsRejected(t *testing.T) {
	syncRun, fake := newTestRun(t)
	fake.addActivity(run5k(1))
	fake.setFile(make([]byte, activities.MaxFITBytes+1))

	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("fetchActivities: %v", err)
	}

	if !fileIsNull(t, syncRun.database, 1) {
		t.Error("want a row with a NULL file")
	}
}

func TestFetchActivitiesRetriesThrottledDownload(t *testing.T) {
	syncRun, fake := newTestRun(t)
	fake.addActivity(run5k(1))
	fake.setHook(func(_ context.Context, made call) error {
		if made.Method == "Download" {
			return garminconnect.ErrRateLimited
		}
		return nil
	})

	if err := syncDay(t, syncRun); !errors.Is(err, errThrottled) {
		t.Fatalf("first fetchActivities = %v, want errThrottled", err)
	}
	if got := storedFileCount(t, syncRun.database, 1); got != 0 {
		t.Errorf("stored files after a throttle = %d, want 0", got)
	}

	fake.setHook(nil)
	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("second fetchActivities: %v", err)
	}
	if got := len(fake.callsOf("Download")); got != 2 {
		t.Errorf("Download called %d times, want 2", got)
	}
	if got := storedFile(t, syncRun.database); len(got) == 0 {
		t.Error("want the file stored after the retry")
	}
}

func TestFetchFilesStopKeepsNoRow(t *testing.T) {
	syncRun, fake := newTestRun(t)
	fake.addActivity(run5k(1))
	ctx, stop := context.WithCancel(t.Context())
	fake.setHook(func(_ context.Context, made call) error {
		if made.Method == "Download" {
			stop()
			return context.Canceled
		}
		return nil
	})

	day := mustDay(t, "2026-12-18")
	if err := syncRun.fetchActivities(ctx, day, day, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("fetchActivities = %v, want context.Canceled", err)
	}
	if got := storedFileCount(t, syncRun.database, 1); got != 0 {
		t.Errorf("stored files after a stop = %d, want 0", got)
	}
}

func TestFetchFilesGoesOnAfterRejection(t *testing.T) {
	syncRun, fake := newTestRun(t)
	fake.addActivity(run5k(1))
	fake.addActivity(run5k(2))
	failed := int64(0)
	fake.setHook(func(_ context.Context, made call) error {
		if made.Method == "Download" && failed == 0 {
			failed = made.ID
			return errors.New("HTTP 500")
		}
		return nil
	})

	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("fetchActivities: %v", err)
	}

	if got := syncErrors(t, syncRun.database); len(got) != 1 || got[0].code != codeFailed || got[0].detail.ActivityID != failed {
		t.Errorf("errors = %+v, want one failed row for activity %d", got, failed)
	}
	if !fileIsNull(t, syncRun.database, failed) {
		t.Errorf("activity %d: want a NULL file row", failed)
	}
	other := int64(3) - failed
	if got := storedFileCount(t, syncRun.database, other); got != 1 || fileIsNull(t, syncRun.database, other) {
		t.Errorf("activity %d stored files = %d, want its file", other, got)
	}
}

func TestFetchFilesStopsOnRunEndingErrors(t *testing.T) {
	for _, test := range []struct {
		name   string
		garmin error
		want   error
	}{
		{"throttle", garminconnect.ErrRateLimited, errThrottled},
		{"rejected key", auth.ErrInvalidKey, errKeyRejected},
		{"401", garminconnect.ErrUnauthorized, errKeyRejected},
		{"forbidden", garminconnect.ErrForbidden, errForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			syncRun, fake := newTestRun(t)
			fake.addActivity(run5k(1))
			fake.addActivity(run5k(2))
			fake.setHook(func(_ context.Context, made call) error {
				if made.Method == "Download" {
					return test.garmin
				}
				return nil
			})

			if err := syncDay(t, syncRun); !errors.Is(err, test.want) {
				t.Errorf("err = %v, want %v", err, test.want)
			}
			downloads := fake.callsOf("Download")
			if len(downloads) != 1 {
				t.Fatalf("Download called %d times, want 1", len(downloads))
			}
			if got := storedFileCount(t, syncRun.database, downloads[0].ID); got != 0 {
				t.Errorf("activity_files rows = %d, want none (not a rejection: downloaded again later)", got)
			}
		})
	}
}

func TestFetchActivitiesRejectedRedownloadKeepsFile(t *testing.T) {
	syncRun, fake := newTestRun(t)
	edited := run5k(1)
	fake.addActivity(edited)
	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("first fetchActivities: %v", err)
	}
	oldFile := storedFile(t, syncRun.database)
	oldSplits := storedSplits(t, syncRun.database)
	edited.DistanceM = 5200
	fake.addActivity(edited)
	fake.setHook(func(_ context.Context, made call) error {
		if made.Method == "Download" {
			return errors.New("HTTP 500")
		}
		return nil
	})

	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("second fetchActivities: %v", err)
	}

	if got := storedFile(t, syncRun.database); !bytes.Equal(got, oldFile) {
		t.Error("the stored file was replaced; want the old file kept")
	}
	if got := storedSplits(t, syncRun.database); !slices.Equal(got, oldSplits) {
		t.Errorf("splits = %+v, want the stored file's splits %+v kept with it", got, oldSplits)
	}
	if got := syncErrors(t, syncRun.database); len(got) != 1 || got[0].detail.ActivityID != 1 {
		t.Errorf("errors = %+v, want one row for activity 1", got)
	}
	fake.setHook(nil)
	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("third fetchActivities: %v", err)
	}
	if got := len(fake.callsOf("Download")); got != 2 {
		t.Errorf("Download called %d times, want 2 (not again after the rejection)", got)
	}
}

func TestFetchActivitiesParseFailure(t *testing.T) {
	syncRun, fake := newTestRun(t)
	fake.addActivity(run5k(1))
	fake.setFile([]byte("not a zip"))

	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("fetchActivities = %v, want nil (a parse failure doesn't fail the type)", err)
	}

	if !fileIsNull(t, syncRun.database, 1) {
		t.Error("want a row with a NULL file (handled as if Garmin returned 400)")
	}
	if got := storedSplits(t, syncRun.database); len(got) != 0 {
		t.Errorf("splits = %+v, want none", got)
	}
	if got := syncErrors(t, syncRun.database); len(got) != 1 || got[0].code != codeParseFailed || got[0].detail.ActivityID != 1 {
		t.Errorf("errors = %+v, want one parse_failed row for activity 1", got)
	}
	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("second fetchActivities: %v", err)
	}
	if got := len(fake.callsOf("Download")); got != 1 {
		t.Errorf("Download called %d times after a parse failure, want 1", got)
	}
}

func TestFetchActivitiesUnreadableRedownloadKeepsFile(t *testing.T) {
	syncRun, fake := newTestRun(t)
	edited := run5k(1)
	fake.addActivity(edited)
	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("first fetchActivities: %v", err)
	}
	oldFile := storedFile(t, syncRun.database)
	oldSplits := storedSplits(t, syncRun.database)
	edited.DistanceM = 5200
	fake.addActivity(edited)
	fake.setFile([]byte("not a zip"))

	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("second fetchActivities: %v", err)
	}

	if got := storedFile(t, syncRun.database); !bytes.Equal(got, oldFile) {
		t.Error("the stored file was replaced; want the old file kept, as for a 400")
	}
	if got := storedSplits(t, syncRun.database); !slices.Equal(got, oldSplits) {
		t.Errorf("splits = %+v, want the stored file's splits %+v kept with it", got, oldSplits)
	}
}

func TestFetchActivitiesRunChangedToAnotherTypeLosesFileAndSplits(t *testing.T) {
	syncRun, fake := newTestRun(t)
	changed := run5k(1)
	fake.addActivity(changed)
	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("first fetchActivities: %v", err)
	}
	changed.TypeKey = "walking"
	fake.addActivity(changed)

	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("second fetchActivities: %v", err)
	}

	if got := storedFileCount(t, syncRun.database, 1); got != 0 {
		t.Errorf("activity_files rows = %d, want none", got)
	}
	if got := storedSplits(t, syncRun.database); len(got) != 0 {
		t.Errorf("splits = %+v, want none", got)
	}
	if got := len(fake.callsOf("Download")); got != 1 {
		t.Errorf("Download called %d times, want 1 (not for the walk)", got)
	}
}

func TestFetchActivitiesNoFileForOtherTypes(t *testing.T) {
	syncRun, fake := newTestRun(t)
	fake.addActivity(fakeActivity{ID: 1, TypeKey: "strength_training", Day: "2026-12-18", DistanceM: 0, DurationS: 1800})

	if err := syncDay(t, syncRun); err != nil {
		t.Fatalf("fetchActivities: %v", err)
	}
	if got := len(fake.callsOf("Download")); got != 0 {
		t.Errorf("Download called %d times, want 0", got)
	}
}

func TestFetchActivitiesListErrors(t *testing.T) {
	for _, test := range []struct {
		name   string
		garmin error
		want   error
		code   string
	}{
		{"throttle", garminconnect.ErrRateLimited, errThrottled, codeThrottled},
		{"rejected key", auth.ErrInvalidKey, errKeyRejected, codeKeyRejected},
		{"401", garminconnect.ErrUnauthorized, errKeyRejected, codeKeyRejected},
		{"forbidden", garminconnect.ErrForbidden, errForbidden, codePermissionsError},
		{"other", errors.New("HTTP 500"), nil, codeFailed},
	} {
		t.Run(test.name, func(t *testing.T) {
			syncRun, fake := newTestRun(t)
			fake.setHook(func(context.Context, call) error { return test.garmin })
			today := mustDay(t, "2026-12-18")

			err := syncRun.fetchActivities(t.Context(), today, today, false)

			if err == nil || !errors.Is(err, test.garmin) || test.want != nil && !errors.Is(err, test.want) {
				t.Errorf("err = %v, want %v wrapping %v", err, test.want, test.garmin)
			}
			if got := syncErrors(t, syncRun.database); len(got) != 1 || got[0].code != test.code {
				t.Errorf("errors = %+v, want one %s row", got, test.code)
			}
		})
	}
}

func TestFetchActivitiesDeletesOnlyOnCatchUp(t *testing.T) {
	for _, deleteMissing := range []bool{false, true} {
		syncRun, fake := newTestRun(t)
		fake.addActivity(run5k(1))
		today := mustDay(t, "2026-12-18")
		if err := syncRun.fetchActivities(t.Context(), today, today, false); err != nil {
			t.Fatalf("fetchActivities: %v", err)
		}
		fake.mutex.Lock()
		delete(fake.activities, 1)
		fake.mutex.Unlock()

		if err := syncRun.fetchActivities(t.Context(), today, today, deleteMissing); err != nil {
			t.Fatalf("fetchActivities: %v", err)
		}

		var count int
		if err := syncRun.database.SQL().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM activities").Scan(&count); err != nil {
			t.Fatalf("count activities: %v", err)
		}
		if want := map[bool]int{false: 1, true: 0}[deleteMissing]; count != want {
			t.Errorf("deleteMissing %v: %d activities stored, want %d", deleteMissing, count, want)
		}
	}
}

func TestFetchHealthUpserts(t *testing.T) {
	syncRun, fake := newTestRun(t)
	fake.addHealthDays(health.TypeSleep, "2026-12-16", "2026-12-17", "2026-12-18")

	if err := syncRun.fetchHealth(t.Context(), health.TypeSleep, mustDay(t, "2026-12-17"), mustDay(t, "2026-12-18")); err != nil {
		t.Fatalf("fetchHealth: %v", err)
	}

	for _, day := range []string{"2026-12-17", "2026-12-18"} {
		stored, err := health.HasDay(t.Context(), syncRun.database, health.TypeSleep, day)
		if err != nil {
			t.Fatalf("HasDay: %v", err)
		}
		if !stored {
			t.Errorf("sleep %s not stored", day)
		}
	}
	if got := fake.callsOf("Sleep"); len(got) != 1 || got[0].From != "2026-12-17" || got[0].To != "2026-12-18" {
		t.Errorf("Sleep calls = %+v, want one for 2026-12-17..2026-12-18", got)
	}
}

func TestFetchHealthForbidden(t *testing.T) {
	syncRun, fake := newTestRun(t)
	fake.setHook(func(context.Context, call) error { return garminconnect.ErrForbidden })
	today := mustDay(t, "2026-12-18")

	err := syncRun.fetchHealth(t.Context(), health.TypeHRV, today, today)

	if !errors.Is(err, errForbidden) {
		t.Errorf("err = %v, want errForbidden", err)
	}
	if got := syncErrors(t, syncRun.database); len(got) != 1 || got[0].code != codePermissionsError || got[0].detail.ItemType != health.TypeHRV {
		t.Errorf("errors = %+v, want one permissions_error row for hrv", got)
	}
}

func TestFetchStoreErrors(t *testing.T) {
	syncRun, fake := newTestRun(t)
	fake.addActivity(run5k(1))
	fake.addHealthDays(health.TypeSleep, "2026-12-18")
	today := mustDay(t, "2026-12-18")
	exec(t, syncRun.database, "CREATE TRIGGER no_activity BEFORE INSERT ON activities BEGIN SELECT RAISE(ABORT, 'no insert'); END")
	exec(t, syncRun.database, "CREATE TRIGGER no_day BEFORE INSERT ON health_days BEGIN SELECT RAISE(ABORT, 'no insert'); END")

	if err := syncRun.fetchActivities(t.Context(), today, today, false); err == nil {
		t.Error("fetchActivities succeeded with a failing store")
	}
	if err := syncRun.fetchActivities(t.Context(), today, today, true); err == nil {
		t.Error("fetchActivities (catch-up) succeeded with a failing store")
	}
	if err := syncRun.fetchHealth(t.Context(), health.TypeSleep, today, today); err == nil {
		t.Error("fetchHealth succeeded with a failing store")
	}
	got := syncErrors(t, syncRun.database)
	if len(got) != 3 {
		t.Fatalf("got %d errors rows, want 3 (upsert, replace, health)", len(got))
	}
	for index, wantType := range []string{typeActivities, typeActivities, health.TypeSleep} {
		if got[index].code != codeStore || got[index].detail.ItemType != wantType {
			t.Errorf("error %d = %+v, want store for %s", index, got[index], wantType)
		}
	}
}
