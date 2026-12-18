package syncer

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"
	"github.com/dianabarsan/garmin-training/garmin-connect/auth"

	"github.com/dianabarsan/vibe-training/internal/activities"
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

// failFirstSeries makes the first Series call fail with err.
func failFirstSeries(fake *fakeGarmin, err error) {
	failed := false
	fake.setHook(func(_ context.Context, made call) error {
		if made.Method != "Series" || failed {
			return nil
		}
		failed = true
		return err
	})
}

func run5k(id int64, day string) fakeActivity {
	return fakeActivity{ID: id, TypeKey: "running", Day: day, DistanceM: 5000, DurationS: 1500}
}

func storedSplits(t *testing.T, database *db.DB, id int64) []activities.Split {
	t.Helper()
	splits, err := activities.GetSplits(t.Context(), database, id)
	if err != nil {
		t.Fatalf("GetSplits(%d): %v", id, err)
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

func TestFetchActivitiesStoresRunWithSplits(t *testing.T) {
	syncRun, fake := newTestRun(t)
	fake.addActivity(run5k(1, "2026-12-18"))
	today := mustDay(t, "2026-12-18")

	if err := syncRun.fetchActivities(t.Context(), today, today, false); err != nil {
		t.Fatalf("fetchActivities: %v", err)
	}

	if got := len(storedSplits(t, syncRun.database, 1)); got != 5 {
		t.Errorf("stored %d splits, want 5", got)
	}
	if got := len(fake.callsOf("Series")); got != 1 {
		t.Errorf("Series called %d times, want 1", got)
	}
}

func TestFetchActivitiesSkipsUnchangedSplits(t *testing.T) {
	syncRun, fake := newTestRun(t)
	fake.addActivity(run5k(1, "2026-12-18"))
	today := mustDay(t, "2026-12-18")

	for range 2 {
		if err := syncRun.fetchActivities(t.Context(), today, today, false); err != nil {
			t.Fatalf("fetchActivities: %v", err)
		}
	}
	if got := len(fake.callsOf("Series")); got != 1 {
		t.Errorf("unchanged: Series called %d times, want 1", got)
	}

	changed := run5k(1, "2026-12-18")
	changed.DistanceM = 6000
	fake.addActivity(changed)
	if err := syncRun.fetchActivities(t.Context(), today, today, false); err != nil {
		t.Fatalf("fetchActivities: %v", err)
	}
	if got := len(fake.callsOf("Series")); got != 2 {
		t.Errorf("changed: Series called %d times, want 2", got)
	}
	if got := len(storedSplits(t, syncRun.database, 1)); got != 6 {
		t.Errorf("stored %d splits after the change, want 6", got)
	}
}

func TestFetchActivitiesRetriesMissingSplits(t *testing.T) {
	syncRun, fake := newTestRun(t)
	fake.addActivity(run5k(1, "2026-12-18"))
	today := mustDay(t, "2026-12-18")
	failFirstSeries(fake, errors.New("HTTP 500"))

	if err := syncRun.fetchActivities(t.Context(), today, today, false); err == nil {
		t.Fatal("first fetchActivities succeeded, want the splits error")
	}
	if err := syncRun.fetchActivities(t.Context(), today, today, false); err != nil {
		t.Fatalf("second fetchActivities: %v", err)
	}

	if got := len(fake.callsOf("Series")); got != 2 {
		t.Errorf("Series called %d times, want 2", got)
	}
	if got := len(storedSplits(t, syncRun.database, 1)); got != 5 {
		t.Errorf("stored %d splits, want 5", got)
	}
}

func TestFetchActivitiesMarksRunWithoutDistance(t *testing.T) {
	syncRun, fake := newTestRun(t)
	treadmill := run5k(1, "2026-12-18")
	treadmill.DistanceM = 0
	fake.addActivity(treadmill)
	today := mustDay(t, "2026-12-18")

	for range 2 {
		if err := syncRun.fetchActivities(t.Context(), today, today, false); err != nil {
			t.Fatalf("fetchActivities: %v", err)
		}
	}

	if got := len(fake.callsOf("Series")); got != 1 {
		t.Errorf("Series called %d times, want 1 (marked no splits after the first)", got)
	}
}

func TestFetchActivitiesGoesOnAfterSplitFailure(t *testing.T) {
	syncRun, fake := newTestRun(t)
	fake.addActivity(run5k(1, "2026-12-17"))
	fake.addActivity(run5k(2, "2026-12-18"))
	failFirstSeries(fake, errors.New("HTTP 500"))

	err := syncRun.fetchActivities(t.Context(), mustDay(t, "2026-12-17"), mustDay(t, "2026-12-18"), false)
	if err == nil {
		t.Fatal("fetchActivities succeeded, want the splits error")
	}

	failedID := fake.callsOf("Series")[0].ID
	otherID := int64(3) - failedID
	if got := len(storedSplits(t, syncRun.database, otherID)); got != 5 {
		t.Errorf("run %d: stored %d splits, want 5", otherID, got)
	}
	got := syncErrors(t, syncRun.database)
	if len(got) != 1 || got[0].code != codeFailed || got[0].linkID != syncRun.syncID ||
		got[0].detail.ItemType != typeActivities || got[0].detail.ActivityID != failedID {
		t.Errorf("errors = %+v, want one failed row for activity %d in sync %d", got, failedID, syncRun.syncID)
	}
}

func TestFetchActivitiesStopsOnRunEndingErrors(t *testing.T) {
	for _, test := range []struct {
		name   string
		garmin error
		want   error
		code   string
	}{
		{"throttle", garminconnect.ErrRateLimited, errThrottled, codeThrottled},
		{"rejected key", auth.ErrInvalidKey, errKeyRejected, codeKeyRejected},
		{"forbidden", garminconnect.ErrForbidden, errForbidden, codePermissionsError},
	} {
		t.Run(test.name, func(t *testing.T) {
			syncRun, fake := newTestRun(t)
			fake.addActivity(run5k(1, "2026-12-17"))
			fake.addActivity(run5k(2, "2026-12-18"))
			failFirstSeries(fake, test.garmin)

			err := syncRun.fetchActivities(t.Context(), mustDay(t, "2026-12-17"), mustDay(t, "2026-12-18"), false)

			if !errors.Is(err, test.want) {
				t.Errorf("err = %v, want %v", err, test.want)
			}
			if got := len(fake.callsOf("Series")); got != 1 {
				t.Errorf("Series called %d times, want 1", got)
			}
			if got := syncErrors(t, syncRun.database); len(got) != 1 || got[0].code != test.code || got[0].detail.RequestsSoFar != 2 {
				t.Errorf("errors = %+v, want one %s row with 2 requests so far (the list and one Series)", got, test.code)
			}
		})
	}
}

func TestFetchActivitiesListErrors(t *testing.T) {
	for _, test := range []struct {
		name   string
		garmin error
		want   error
		code   string
	}{
		{"rejected key", auth.ErrInvalidKey, errKeyRejected, codeKeyRejected},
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
			if got := syncErrors(t, syncRun.database); len(got) != 1 || got[0].code != test.code || got[0].detail.ActivityID != 0 {
				t.Errorf("errors = %+v, want one %s row without an activity", got, test.code)
			}
		})
	}
}

func TestFetchActivitiesDeletesOnlyOnCatchUp(t *testing.T) {
	for _, deleteMissing := range []bool{false, true} {
		syncRun, fake := newTestRun(t)
		fake.addActivity(run5k(1, "2026-12-18"))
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
	fake.addActivity(run5k(1, "2026-12-18"))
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

func TestFetchSplitsStoreErrors(t *testing.T) {
	today := time.Date(2026, 12, 18, 0, 0, 0, 0, testZone())
	for _, test := range []struct {
		name      string
		distanceM float64
		// breakStore runs after a first fetch stored the run (its splits
		// request failed), so the second fetch fails at the splits step only.
		breakStore string
	}{
		{"needs splits", 5000, "DROP TABLE splits"},
		{"replace splits", 5000, "CREATE TRIGGER no_splits BEFORE INSERT ON splits BEGIN SELECT RAISE(ABORT, 'no insert'); END"},
		{"mark no splits", 0, "CREATE TRIGGER no_mark BEFORE UPDATE OF no_splits ON activities BEGIN SELECT RAISE(ABORT, 'no update'); END"},
	} {
		t.Run(test.name, func(t *testing.T) {
			syncRun, fake := newTestRun(t)
			activity := run5k(1, "2026-12-18")
			activity.DistanceM = test.distanceM
			fake.addActivity(activity)
			failFirstSeries(fake, errors.New("HTTP 500"))
			if err := syncRun.fetchActivities(t.Context(), today, today, false); err == nil {
				t.Fatal("first fetchActivities succeeded, want the splits error")
			}
			exec(t, syncRun.database, test.breakStore)

			if err := syncRun.fetchActivities(t.Context(), today, today, false); err == nil {
				t.Fatal("fetchActivities succeeded with a failing store")
			}

			got := syncErrors(t, syncRun.database)
			if len(got) != 2 || got[1].code != codeStore || got[1].detail.ActivityID != 1 {
				t.Errorf("errors = %+v, want the first fetch's failed row, then one store row for activity 1", got)
			}
		})
	}
}
