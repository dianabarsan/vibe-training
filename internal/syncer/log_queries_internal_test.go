package syncer

import (
	"database/sql"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// addSync records one ended sync started at at, with the given result per
// item type.
func addSync(t *testing.T, database *db.DB, at time.Time, catchup bool, results map[string]result) int64 {
	t.Helper()
	types := make([]string, 0, len(results))
	for itemType := range results {
		types = append(types, itemType)
	}
	id, err := startSync(t.Context(), database, "app_open", catchup, at, types)
	if err != nil {
		t.Fatalf("startSync: %v", err)
	}
	for itemType, outcome := range results {
		if err := setResult(t.Context(), database, id, itemType, outcome); err != nil {
			t.Fatalf("setResult: %v", err)
		}
	}
	if err := finishSync(t.Context(), database, id, outcomeDone, at.Add(time.Minute), 0); err != nil {
		t.Fatalf("finishSync: %v", err)
	}
	return id
}

// readResult reads the detail row of itemType in sync id.
func readResult(t *testing.T, database *db.DB, id int64, itemType string) result {
	t.Helper()
	var got result
	err := database.SQL().QueryRowContext(
		t.Context(),
		`SELECT success, retry FROM sync_log_detail WHERE sync_id = ? AND item_type = ?`,
		id,
		itemType,
	).Scan(&got.success, &got.retry)
	if err != nil {
		t.Fatalf("read %s of sync %d: %v", itemType, id, err)
	}
	return got
}

var (
	succeeded     = result{success: true}
	failedForGood = result{}
	failedRetry   = result{retry: true}
)

func TestStartSyncAddsDetailRows(t *testing.T) {
	database := openTestDB(t)
	at := localTime(t, "2026-12-18", "08:00")

	id, err := startSync(t.Context(), database, "timer", true, at, []string{"activities", "sleep"})
	if err != nil {
		t.Fatalf("startSync: %v", err)
	}

	var startedAt, trigger string
	var catchup bool
	var endedAt sql.NullString
	err = database.SQL().QueryRowContext(
		t.Context(),
		`SELECT started_at, trigger, catchup, ended_at FROM sync_log WHERE id = ?`,
		id,
	).Scan(&startedAt, &trigger, &catchup, &endedAt)
	if err != nil {
		t.Fatalf("read sync_log: %v", err)
	}
	if startedAt != db.FormatTime(at) || trigger != "timer" || !catchup || endedAt.Valid {
		t.Errorf("sync_log row = (%s, %s, %v, %v), want (%s, timer, true, NULL)", startedAt, trigger, catchup, endedAt, db.FormatTime(at))
	}
	for _, itemType := range []string{"activities", "sleep"} {
		if got := readResult(t, database, id, itemType); got != failedForGood {
			t.Errorf("%s = %+v, want (false, false)", itemType, got)
		}
	}
}

func TestRetryFailedKeepsSuccesses(t *testing.T) {
	database := openTestDB(t)
	id, err := startSync(t.Context(), database, "app_open", true, localTime(t, "2026-12-18", "08:00"), []string{"activities", "sleep"})
	if err != nil {
		t.Fatalf("startSync: %v", err)
	}
	if err := setResult(t.Context(), database, id, "activities", succeeded); err != nil {
		t.Fatalf("setResult: %v", err)
	}

	if err := retryFailed(t.Context(), database, id); err != nil {
		t.Fatalf("retryFailed: %v", err)
	}

	if got := readResult(t, database, id, "activities"); got != succeeded {
		t.Errorf("activities = %+v, want (true, false)", got)
	}
	if got := readResult(t, database, id, "sleep"); got != failedRetry {
		t.Errorf("sleep = %+v, want (false, true)", got)
	}
}

func TestFinishSync(t *testing.T) {
	database := openTestDB(t)
	start := localTime(t, "2026-12-18", "08:00")
	id, err := startSync(t.Context(), database, "app_open", false, start, []string{"sleep"})
	if err != nil {
		t.Fatalf("startSync: %v", err)
	}
	errorID := addErrorRow(t, database)

	if err := finishSync(t.Context(), database, id, outcomeFailed, start.Add(90*time.Second), errorID); err != nil {
		t.Fatalf("finishSync: %v", err)
	}

	var endedAt, outcome string
	var duration int64
	var gotErrorID sql.NullInt64
	err = database.SQL().QueryRowContext(
		t.Context(),
		`SELECT ended_at, duration_ms, outcome, error_id FROM sync_log WHERE id = ?`,
		id,
	).Scan(&endedAt, &duration, &outcome, &gotErrorID)
	if err != nil {
		t.Fatalf("read sync_log: %v", err)
	}
	if endedAt != db.FormatTime(start.Add(90*time.Second)) || duration != 90000 || outcome != outcomeFailed || gotErrorID.Int64 != errorID {
		t.Errorf("finished row = (%s, %d, %s, %v), want (%s, 90000, failed, %d)", endedAt, duration, outcome, gotErrorID, db.FormatTime(start.Add(90*time.Second)), errorID)
	}
}

func TestFinishSyncWithoutError(t *testing.T) {
	database := openTestDB(t)
	start := localTime(t, "2026-12-18", "08:00")
	id, err := startSync(t.Context(), database, "app_open", false, start, []string{"sleep"})
	if err != nil {
		t.Fatalf("startSync: %v", err)
	}

	if err := finishSync(t.Context(), database, id, outcomeDone, start, 0); err != nil {
		t.Fatalf("finishSync: %v", err)
	}

	var errorID sql.NullInt64
	if err := database.SQL().QueryRowContext(t.Context(), `SELECT error_id FROM sync_log WHERE id = ?`, id).Scan(&errorID); err != nil {
		t.Fatalf("read error_id: %v", err)
	}
	if errorID.Valid {
		t.Errorf("error_id = %d, want NULL", errorID.Int64)
	}
}

func TestFinishSyncUnknownID(t *testing.T) {
	database := openTestDB(t)
	if err := finishSync(t.Context(), database, 42, outcomeDone, localTime(t, "2026-12-18", "08:00"), 0); err == nil {
		t.Error("finishSync of a missing sync succeeded")
	}
}

func TestTypeHistory(t *testing.T) {
	today := dayStart(mustDay(t, "2026-12-18"), testZone())
	yesterday := localTime(t, "2026-12-17", "07:00")

	t.Run("three permanent failures today", func(t *testing.T) {
		database := openTestDB(t)
		addSync(t, database, yesterday, true, map[string]result{"sleep": succeeded})
		addSync(t, database, localTime(t, "2026-12-18", "08:00"), true, map[string]result{"sleep": failedForGood})
		addSync(t, database, localTime(t, "2026-12-18", "08:30"), false, map[string]result{"sleep": succeeded})
		addSync(t, database, localTime(t, "2026-12-18", "09:00"), true, map[string]result{"sleep": failedForGood})
		addSync(t, database, localTime(t, "2026-12-18", "10:00"), true, map[string]result{"sleep": failedForGood})

		got, err := getTypeHistory(t.Context(), database, "sleep", today)
		if err != nil {
			t.Fatalf("getTypeHistory: %v", err)
		}
		if !got.lastCatchup.Equal(yesterday) || got.permanentFailsToday != 3 {
			t.Errorf("history = (%s, %d), want (%s, 3)", got.lastCatchup, got.permanentFailsToday, yesterday)
		}
	})

	t.Run("a retry stops the count", func(t *testing.T) {
		database := openTestDB(t)
		addSync(t, database, yesterday, true, map[string]result{"sleep": succeeded})
		addSync(t, database, localTime(t, "2026-12-18", "08:00"), true, map[string]result{"sleep": failedForGood})
		addSync(t, database, localTime(t, "2026-12-18", "09:00"), true, map[string]result{"sleep": failedRetry})
		addSync(t, database, localTime(t, "2026-12-18", "10:00"), true, map[string]result{"sleep": failedForGood})

		got, err := getTypeHistory(t.Context(), database, "sleep", today)
		if err != nil {
			t.Fatalf("getTypeHistory: %v", err)
		}
		if got.permanentFailsToday != 1 {
			t.Errorf("permanentFailsToday = %d, want 1", got.permanentFailsToday)
		}
	})

	t.Run("other types don't count", func(t *testing.T) {
		database := openTestDB(t)
		addSync(t, database, yesterday, true, map[string]result{"sleep": succeeded, "hrv": succeeded})
		addSync(t, database, localTime(t, "2026-12-18", "08:00"), true, map[string]result{"hrv": succeeded, "sleep": failedForGood})

		got, err := getTypeHistory(t.Context(), database, "hrv", today)
		if err != nil {
			t.Fatalf("getTypeHistory: %v", err)
		}
		want := localTime(t, "2026-12-18", "08:00")
		if !got.lastCatchup.Equal(want) || got.permanentFailsToday != 0 {
			t.Errorf("history = (%s, %d), want (%s, 0)", got.lastCatchup, got.permanentFailsToday, want)
		}
	})

	t.Run("never caught up", func(t *testing.T) {
		database := openTestDB(t)
		got, err := getTypeHistory(t.Context(), database, "sleep", today)
		if err != nil {
			t.Fatalf("getTypeHistory: %v", err)
		}
		if !got.lastCatchup.IsZero() || got.permanentFailsToday != 0 {
			t.Errorf("history = %+v, want zero", got)
		}
	})
}

func TestTypeHistoryLocalDay(t *testing.T) {
	database := openTestDB(t)
	// testZone is UTC+2: 21:59:59 UTC on Dec 17 is 23:59:59 on Dec 17 (not
	// today); 22:00 and 23:30 UTC are 00:00 and 01:30 on Dec 18 (today).
	addSync(t, database, time.Date(2026, 12, 17, 21, 59, 59, 0, time.UTC), true, map[string]result{"sleep": failedForGood})
	addSync(t, database, time.Date(2026, 12, 17, 22, 0, 0, 0, time.UTC), true, map[string]result{"sleep": failedForGood})
	addSync(t, database, time.Date(2026, 12, 17, 23, 30, 0, 0, time.UTC), true, map[string]result{"sleep": failedForGood})

	got, err := getTypeHistory(t.Context(), database, "sleep", dayStart(mustDay(t, "2026-12-18"), testZone()))
	if err != nil {
		t.Fatalf("getTypeHistory: %v", err)
	}
	if got.permanentFailsToday != 2 {
		t.Errorf("permanentFailsToday = %d, want 2", got.permanentFailsToday)
	}
}

func TestLastSync(t *testing.T) {
	database := openTestDB(t)

	got, err := getLastSync(t.Context(), database)
	if err != nil {
		t.Fatalf("getLastSync: %v", err)
	}
	if got != (lastSync{}) {
		t.Errorf("no syncs: got %+v, want zero", got)
	}

	firstStart := localTime(t, "2026-12-18", "08:00")
	addSync(t, database, firstStart, true, map[string]result{"sleep": succeeded, "hrv": succeeded})
	secondID := addSync(t, database, localTime(t, "2026-12-18", "09:00"), false, map[string]result{"sleep": succeeded, "hrv": failedForGood})

	got, err = getLastSync(t.Context(), database)
	if err != nil {
		t.Fatalf("getLastSync: %v", err)
	}
	want := lastSync{id: secondID, endAt: firstStart.Add(time.Minute), done: false}
	if got.id != want.id || !got.endAt.Equal(want.endAt) || got.done {
		t.Errorf("one failed row: got %+v, want %+v", got, want)
	}

	thirdStart := localTime(t, "2026-12-18", "10:00")
	thirdID := addSync(t, database, thirdStart, false, map[string]result{"sleep": succeeded})
	got, err = getLastSync(t.Context(), database)
	if err != nil {
		t.Fatalf("getLastSync: %v", err)
	}
	if got.id != thirdID || !got.endAt.Equal(thirdStart.Add(time.Minute)) || !got.done {
		t.Errorf("all succeeded: got %+v, want {%d %s true}", got, thirdID, thirdStart.Add(time.Minute))
	}

	openID, err := startSync(t.Context(), database, "app_open", false, localTime(t, "2026-12-18", "11:00"), []string{"sleep"})
	if err != nil {
		t.Fatalf("startSync: %v", err)
	}
	if err := setResult(t.Context(), database, openID, "sleep", succeeded); err != nil {
		t.Fatalf("setResult: %v", err)
	}
	got, err = getLastSync(t.Context(), database)
	if err != nil {
		t.Fatalf("getLastSync: %v", err)
	}
	if got.id != openID || got.done || !got.endAt.Equal(thirdStart.Add(time.Minute)) {
		t.Errorf("newest not ended: got %+v, want {%d %s false}", got, openID, thirdStart.Add(time.Minute))
	}
}

func TestLastSyncIgnoresRefreshes(t *testing.T) {
	database := openTestDB(t)
	start := localTime(t, "2026-12-18", "08:00")
	syncID := addSync(t, database, start, true, map[string]result{"sleep": succeeded})
	for _, outcome := range []result{succeeded, failedForGood} {
		refreshID, err := startSync(t.Context(), database, triggerActivityRefresh, false, start.Add(time.Hour), []string{typeActivities})
		if err != nil {
			t.Fatalf("startSync: %v", err)
		}
		if err := setResult(t.Context(), database, refreshID, typeActivities, outcome); err != nil {
			t.Fatalf("setResult: %v", err)
		}
		if err := finishSync(t.Context(), database, refreshID, outcomeDone, start.Add(2*time.Hour), 0); err != nil {
			t.Fatalf("finishSync: %v", err)
		}

		got, err := getLastSync(t.Context(), database)
		if err != nil {
			t.Fatalf("getLastSync: %v", err)
		}
		if got.id != syncID || !got.done || !got.endAt.Equal(start.Add(time.Minute)) {
			t.Errorf("after a refresh (%+v): got %+v, want the sync %d, done, ended %s", outcome, got, syncID, start.Add(time.Minute))
		}
	}
}

func TestPreviousSync(t *testing.T) {
	database := openTestDB(t)

	_, _, found, err := getPreviousSync(t.Context(), database)
	if err != nil {
		t.Fatalf("getPreviousSync: %v", err)
	}
	if found {
		t.Error("found a previous sync in an empty table")
	}

	addSync(t, database, localTime(t, "2026-12-18", "08:00"), true, map[string]result{"sleep": succeeded})
	openID, err := startSync(t.Context(), database, "app_open", false, localTime(t, "2026-12-18", "09:00"), []string{"sleep"})
	if err != nil {
		t.Fatalf("startSync: %v", err)
	}

	id, ended, found, err := getPreviousSync(t.Context(), database)
	if err != nil {
		t.Fatalf("getPreviousSync: %v", err)
	}
	if id != openID || ended || !found {
		t.Errorf("previous = (%d, ended %v, found %v), want (%d, false, true)", id, ended, found, openID)
	}
}

func TestQueriesReportStoreErrors(t *testing.T) {
	database := openTestDB(t)
	if err := database.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	at := localTime(t, "2026-12-18", "08:00")
	if _, err := startSync(t.Context(), database, "app_open", false, at, []string{"sleep"}); err == nil {
		t.Error("startSync on a closed database succeeded")
	}
	if err := setResult(t.Context(), database, 1, "sleep", succeeded); err == nil {
		t.Error("setResult on a closed database succeeded")
	}
	if err := retryFailed(t.Context(), database, 1); err == nil {
		t.Error("retryFailed on a closed database succeeded")
	}
	if _, _, _, err := getPreviousSync(t.Context(), database); err == nil {
		t.Error("getPreviousSync on a closed database succeeded")
	}
	if _, err := getTypeHistory(t.Context(), database, "sleep", at); err == nil {
		t.Error("getTypeHistory on a closed database succeeded")
	}
	if _, err := getLastSync(t.Context(), database); err == nil {
		t.Error("getLastSync on a closed database succeeded")
	}
}

// exec runs statement on database or fails the test.
func exec(t *testing.T, database *db.DB, statement string) {
	t.Helper()
	if _, err := database.SQL().ExecContext(t.Context(), statement); err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
}

func TestStartSyncFailsAsAWhole(t *testing.T) {
	for _, table := range []string{"sync_log", "sync_log_detail"} {
		t.Run(table, func(t *testing.T) {
			database := openTestDB(t)
			exec(t, database, "CREATE TRIGGER no_insert BEFORE INSERT ON "+table+" BEGIN SELECT RAISE(ABORT, 'no insert'); END")

			if _, err := startSync(t.Context(), database, "app_open", false, localTime(t, "2026-12-18", "08:00"), []string{"sleep"}); err == nil {
				t.Fatal("startSync succeeded")
			}
			var count int
			if err := database.SQL().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM sync_log").Scan(&count); err != nil {
				t.Fatalf("count: %v", err)
			}
			if count != 0 {
				t.Errorf("sync_log has %d rows after a failed start, want 0", count)
			}
		})
	}
}

func TestQueriesRejectBadStoredValues(t *testing.T) {
	today := dayStart(mustDay(t, "2026-12-18"), testZone())

	t.Run("finishSync with a bad start time", func(t *testing.T) {
		database := openTestDB(t)
		id := addSync(t, database, localTime(t, "2026-12-18", "08:00"), false, map[string]result{"sleep": succeeded})
		exec(t, database, "UPDATE sync_log SET started_at = 'bad'")
		if err := finishSync(t.Context(), database, id, outcomeDone, localTime(t, "2026-12-18", "09:00"), 0); err == nil {
			t.Error("finishSync succeeded")
		}
	})

	t.Run("getTypeHistory with a bad start time", func(t *testing.T) {
		database := openTestDB(t)
		addSync(t, database, localTime(t, "2026-12-18", "08:00"), true, map[string]result{"sleep": succeeded})
		exec(t, database, "UPDATE sync_log SET started_at = 'bad'")
		if _, err := getTypeHistory(t.Context(), database, "sleep", today); err == nil {
			t.Error("getTypeHistory succeeded")
		}
	})

	t.Run("getTypeHistory with a bad result today", func(t *testing.T) {
		database := openTestDB(t)
		addSync(t, database, localTime(t, "2026-12-18", "08:00"), true, map[string]result{"sleep": failedForGood})
		exec(t, database, "UPDATE sync_log_detail SET retry = 'x'")
		if _, err := getTypeHistory(t.Context(), database, "sleep", today); err == nil {
			t.Error("getTypeHistory succeeded")
		}
	})

	t.Run("getLastSync with a bad end time", func(t *testing.T) {
		database := openTestDB(t)
		addSync(t, database, localTime(t, "2026-12-18", "08:00"), false, map[string]result{"sleep": succeeded})
		exec(t, database, "UPDATE sync_log SET ended_at = 'bad'")
		if _, err := getLastSync(t.Context(), database); err == nil {
			t.Error("getLastSync succeeded")
		}
	})
}
