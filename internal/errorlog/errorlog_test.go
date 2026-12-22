package errorlog_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
)

func openStore(t *testing.T) *db.DB {
	t.Helper()
	database, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), time.UTC)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() }) // nothing to recover from at test end
	return database
}

func recordError(t *testing.T, database *db.DB, entry errorlog.Error) int64 {
	t.Helper()
	id, err := errorlog.Add(t.Context(), database.SQL(), entry)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	return id
}

func listErrors(t *testing.T, database *db.DB, errorType string, limit int) []errorlog.Error {
	t.Helper()
	got, err := errorlog.Recent(t.Context(), database.SQL(), errorType, limit)
	if err != nil {
		t.Fatalf("Recent(%q, %d): %v", errorType, limit, err)
	}
	return got
}

func TestRecordErrorRoundTrip(t *testing.T) {
	database := openStore(t)
	at := time.Date(2026, 12, 8, 9, 30, 0, 500, time.UTC)
	linked := errorlog.Error{At: at, Type: "sync", Code: "throttled", Message: "rate limited", Detail: `{"phase":"health"}`, LinkID: 7}
	bare := errorlog.Error{At: at.Add(time.Second), Type: "tool", ToolName: "get_sleep", Code: "not_found", Message: "no sleep"}
	linked.ID = recordError(t, database, linked)
	bare.ID = recordError(t, database, bare)

	for _, want := range []errorlog.Error{linked, bare} {
		got := listErrors(t, database, want.Type, 10)
		if len(got) != 1 || !got[0].At.Equal(want.At) {
			t.Fatalf("Errors(%q) = %+v, want one row at %v", want.Type, got, want.At)
		}
		got[0].At = want.At
		if got[0] != want {
			t.Errorf("Errors(%q)[0] = %+v, want %+v (LinkID 0 means none)", want.Type, got[0], want)
		}
	}
}

func TestErrorsFilteredByTypeNewestFirst(t *testing.T) {
	database := openStore(t)
	base := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	oldest := recordError(t, database, errorlog.Error{At: base, Type: "sync", Message: "oldest"})
	recordError(t, database, errorlog.Error{At: base.Add(time.Minute), Type: "model", Message: "other type"})
	newest := recordError(t, database, errorlog.Error{At: base.Add(2 * time.Minute), Type: "sync", Message: "newest"})

	got := listErrors(t, database, "sync", 10)
	if len(got) != 2 || got[0].ID != newest || got[1].ID != oldest {
		t.Fatalf("Errors(sync) = %+v, want ids [%d %d]", got, newest, oldest)
	}
	if got := listErrors(t, database, "sync", 1); len(got) != 1 || got[0].ID != newest {
		t.Errorf("Errors(sync, 1) = %+v, want only the newest", got)
	}
	if got := listErrors(t, database, "embedding", 10); len(got) != 0 {
		t.Errorf("Errors(embedding) = %+v, want none", got)
	}
	if _, err := errorlog.Recent(t.Context(), database.SQL(), "sync", 0); err == nil {
		t.Error("Errors with limit 0 succeeded, want error")
	}
}

func TestAddInTransactionRollsBack(t *testing.T) {
	database := openStore(t)
	rollback := errors.New("roll back")

	err := database.InTx(t.Context(), func(tx *sql.Tx) error {
		if _, err := errorlog.Add(t.Context(), tx, errorlog.Error{At: time.Now(), Type: "model", Message: "inside"}); err != nil {
			t.Fatalf("Add in transaction: %v", err)
		}
		return rollback
	})

	if !errors.Is(err, rollback) {
		t.Fatalf("InTx = %v, want the work's error", err)
	}
	if got := listErrors(t, database, "model", 10); len(got) != 0 {
		t.Errorf("Recent after rollback = %+v, want none", got)
	}
}

// TestAddStoresTimeLikeDB pins errorlog's copy of the time format to db's, so
// the joins in db read errors.at the same way.
func TestAddStoresTimeLikeDB(t *testing.T) {
	database := openStore(t)
	at := time.Date(2026, 12, 14, 9, 30, 0, 123, time.FixedZone("CET", 3600))
	id := recordError(t, database, errorlog.Error{At: at, Type: "sync"})

	var stored string
	if err := database.SQL().QueryRowContext(t.Context(), `SELECT at FROM errors WHERE id = ?`, id).Scan(&stored); err != nil {
		t.Fatal(err)
	}

	if want := db.FormatTime(at); stored != want {
		t.Errorf("stored at = %q, want %q (db.FormatTime)", stored, want)
	}
}

func TestClosedDatabaseFails(t *testing.T) {
	database := openStore(t)
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := errorlog.Add(t.Context(), database.SQL(), errorlog.Error{Type: "sync"}); err == nil {
		t.Error("Add on a closed database: no error")
	}
	if _, err := errorlog.Recent(t.Context(), database.SQL(), "sync", 1); err == nil {
		t.Error("Recent on a closed database: no error")
	}
}

func TestZeroTimeRoundTrips(t *testing.T) {
	database := openStore(t)
	recordError(t, database, errorlog.Error{Type: "sync", Message: "no time"})

	got := listErrors(t, database, "sync", 10)

	if len(got) != 1 || !got[0].At.IsZero() {
		t.Errorf("Recent = %+v, want one row with a zero time", got)
	}
}

func TestRecentRejectsBadStoredTime(t *testing.T) {
	database := openStore(t)
	if _, err := database.SQL().ExecContext(t.Context(), `INSERT INTO errors (at, type, code, message, detail, tool_name) VALUES ('yesterday', 'sync', '', '', '', '')`); err != nil {
		t.Fatal(err)
	}

	if _, err := errorlog.Recent(t.Context(), database.SQL(), "sync", 10); err == nil {
		t.Error("Recent read a bad stored time without error")
	}
}

func TestRecentRejectsBadStoredLink(t *testing.T) {
	database := openStore(t)
	if _, err := database.SQL().ExecContext(t.Context(), `INSERT INTO errors (at, type, link_id) VALUES ('', 'sync', 'not a number')`); err != nil {
		t.Fatal(err)
	}

	if _, err := errorlog.Recent(t.Context(), database.SQL(), "sync", 10); err == nil {
		t.Error("Recent read a bad stored link id without error")
	}
}
