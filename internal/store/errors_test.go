package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/store"
)

func recordError(t *testing.T, db *store.Store, entry store.Error) int64 {
	t.Helper()
	id, err := db.RecordError(t.Context(), entry)
	if err != nil {
		t.Fatalf("RecordError: %v", err)
	}
	return id
}

func listErrors(t *testing.T, db *store.Store, errorType string, limit int) []store.Error {
	t.Helper()
	got, err := db.Errors(t.Context(), errorType, limit)
	if err != nil {
		t.Fatalf("Errors(%q, %d): %v", errorType, limit, err)
	}
	return got
}

func TestRecordErrorRoundTrip(t *testing.T) {
	db := openStore(t)
	at := time.Date(2026, 12, 8, 9, 30, 0, 500, time.UTC)
	linked := store.Error{At: at, Type: "sync", Code: "throttled", Message: "rate limited", Detail: `{"phase":"health"}`, LinkID: 7}
	bare := store.Error{At: at.Add(time.Second), Type: "tool", ToolName: "get_sleep", Code: "not_found", Message: "no sleep"}
	linked.ID = recordError(t, db, linked)
	bare.ID = recordError(t, db, bare)

	for _, want := range []store.Error{linked, bare} {
		got := listErrors(t, db, want.Type, 10)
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
	db := openStore(t)
	base := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	oldest := recordError(t, db, store.Error{At: base, Type: "sync", Message: "oldest"})
	recordError(t, db, store.Error{At: base.Add(time.Minute), Type: "model", Message: "other type"})
	newest := recordError(t, db, store.Error{At: base.Add(2 * time.Minute), Type: "sync", Message: "newest"})

	got := listErrors(t, db, "sync", 10)
	if len(got) != 2 || got[0].ID != newest || got[1].ID != oldest {
		t.Fatalf("Errors(sync) = %+v, want ids [%d %d]", got, newest, oldest)
	}
	if got := listErrors(t, db, "sync", 1); len(got) != 1 || got[0].ID != newest {
		t.Errorf("Errors(sync, 1) = %+v, want only the newest", got)
	}
	if got := listErrors(t, db, "embedding", 10); len(got) != 0 {
		t.Errorf("Errors(embedding) = %+v, want none", got)
	}
	if _, err := db.Errors(t.Context(), "sync", 0); err == nil {
		t.Error("Errors with limit 0 succeeded, want error")
	}
}

func TestErrorMessage(t *testing.T) {
	db := openStore(t)
	id := recordError(t, db, store.Error{At: time.Now(), Type: "tool", Message: "no sleep"})

	got, err := db.ErrorMessage(t.Context(), id)
	if err != nil || got != "no sleep" {
		t.Errorf("ErrorMessage(%d) = %q, %v, want %q", id, got, err, "no sleep")
	}
	if _, err := db.ErrorMessage(t.Context(), id+1); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("ErrorMessage(unknown) error = %v, want ErrNotFound", err)
	}
}
