package db_test

import (
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
)

func recordError(t *testing.T, database *db.DB, entry db.Error) int64 {
	t.Helper()
	id, err := database.RecordError(t.Context(), entry)
	if err != nil {
		t.Fatalf("RecordError: %v", err)
	}
	return id
}

func listErrors(t *testing.T, database *db.DB, errorType string, limit int) []db.Error {
	t.Helper()
	got, err := database.Errors(t.Context(), errorType, limit)
	if err != nil {
		t.Fatalf("Errors(%q, %d): %v", errorType, limit, err)
	}
	return got
}

func TestRecordErrorRoundTrip(t *testing.T) {
	database := openStore(t)
	at := time.Date(2026, 12, 8, 9, 30, 0, 500, time.UTC)
	linked := db.Error{At: at, Type: "sync", Code: "throttled", Message: "rate limited", Detail: `{"phase":"health"}`, LinkID: 7}
	bare := db.Error{At: at.Add(time.Second), Type: "tool", ToolName: "get_sleep", Code: "not_found", Message: "no sleep"}
	linked.ID = recordError(t, database, linked)
	bare.ID = recordError(t, database, bare)

	for _, want := range []db.Error{linked, bare} {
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
	oldest := recordError(t, database, db.Error{At: base, Type: "sync", Message: "oldest"})
	recordError(t, database, db.Error{At: base.Add(time.Minute), Type: "model", Message: "other type"})
	newest := recordError(t, database, db.Error{At: base.Add(2 * time.Minute), Type: "sync", Message: "newest"})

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
	if _, err := database.Errors(t.Context(), "sync", 0); err == nil {
		t.Error("Errors with limit 0 succeeded, want error")
	}
}
