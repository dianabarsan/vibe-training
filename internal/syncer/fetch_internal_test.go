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

// Garmin removed the activity details endpoint, so the sync fetches no
// splits until they come from the activity file (owner, 2026-12-18).
func TestFetchActivitiesFetchesNoSplits(t *testing.T) {
	syncRun, fake := newTestRun(t)
	fake.addActivity(run5k(1, "2026-12-18"))
	today := mustDay(t, "2026-12-18")

	if err := syncRun.fetchActivities(t.Context(), today, today, false); err != nil {
		t.Fatalf("fetchActivities: %v", err)
	}

	if got := len(fake.callsOf("Series")); got != 0 {
		t.Errorf("Series called %d times, want 0", got)
	}
	if got := len(storedSplits(t, syncRun.database, 1)); got != 0 {
		t.Errorf("stored %d splits, want 0", got)
	}
	var count int
	if err := syncRun.database.SQL().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM activities").Scan(&count); err != nil || count != 1 {
		t.Errorf("stored %d activities (%v), want 1", count, err)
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
