package activities_test

import (
	"errors"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/db"
)

// storedFile returns activityID's stored file, its download time and the
// number of rows stored for it.
func storedFile(t *testing.T, database *db.DB, activityID int64) (file []byte, downloadedAt string, count int) {
	t.Helper()
	err := database.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM activity_files WHERE activity_id = ?`, activityID).Scan(&count)
	if err != nil {
		t.Fatalf("count activity_files: %v", err)
	}
	if count == 0 {
		return nil, "", 0
	}
	err = database.SQL().QueryRowContext(t.Context(), `SELECT file, downloaded_at FROM activity_files WHERE activity_id = ?`, activityID).Scan(&file, &downloadedAt)
	if err != nil {
		t.Fatalf("read activity_files: %v", err)
	}
	return file, downloadedAt, count
}

func TestStoreFileReplaces(t *testing.T) {
	database := openStore(t)
	first := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	second := first.Add(time.Hour)

	if err := activities.StoreFile(t.Context(), database, 1, []byte("a"), first); err != nil {
		t.Fatalf("first StoreFile: %v", err)
	}
	if err := activities.StoreFile(t.Context(), database, 1, []byte("b"), second); err != nil {
		t.Fatalf("second StoreFile: %v", err)
	}

	file, downloadedAt, count := storedFile(t, database, 1)
	if count != 1 || string(file) != "b" || downloadedAt != db.FormatTime(second) {
		t.Errorf("stored = %d rows, %q at %s; want 1 row, \"b\" at %s", count, file, downloadedAt, db.FormatTime(second))
	}
}

func TestStoreFileError(t *testing.T) {
	database := openStore(t)
	breakDatabase(t, database)
	if err := activities.StoreFile(t.Context(), database, 1, []byte("a"), time.Now()); err == nil {
		t.Error("StoreFile succeeded on a broken database")
	}
}

func TestHasFile(t *testing.T) {
	database := openStore(t)
	if has, err := activities.HasFile(t.Context(), database, 1); err != nil || has {
		t.Fatalf("HasFile before StoreFile = %v, %v; want false", has, err)
	}
	if err := activities.StoreFile(t.Context(), database, 1, []byte("a"), time.Now()); err != nil {
		t.Fatalf("StoreFile: %v", err)
	}
	if has, err := activities.HasFile(t.Context(), database, 1); err != nil || !has {
		t.Errorf("HasFile after StoreFile = %v, %v; want true", has, err)
	}
	breakDatabase(t, database)
	if _, err := activities.HasFile(t.Context(), database, 1); err == nil {
		t.Error("HasFile succeeded on a broken database")
	}
}

func TestDeleteKeepsFile(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	mustUpsert(t, database, run(1, "2026-12-16"))
	splits := []activities.Split{{Index: 1, DistanceM: 1000, DurationS: 300}, {Index: 2, DistanceM: 500, DurationS: 150}}
	if err := activities.ReplaceSplits(ctx, database, 1, splits); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	if err := activities.StoreFile(ctx, database, 1, []byte("zip"), time.Now()); err != nil {
		t.Fatalf("StoreFile: %v", err)
	}

	if err := activities.Delete(ctx, database, 1); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	if _, err := activities.GetByID(ctx, database, 1); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("GetByID after Delete = %v, want ErrNotFound", err)
	}
	var splitRows int
	if err := database.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM splits WHERE activity_id = 1`).Scan(&splitRows); err != nil || splitRows != 0 {
		t.Errorf("splits rows after Delete = %d, %v; want 0", splitRows, err)
	}
	if has, err := activities.HasFile(ctx, database, 1); err != nil || !has {
		t.Errorf("HasFile after Delete = %v, %v; want true", has, err)
	}
	if err := activities.Delete(ctx, database, 999); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("Delete(999) = %v, want ErrNotFound", err)
	}
	breakDatabase(t, database)
	if err := activities.Delete(ctx, database, 1); err == nil || errors.Is(err, db.ErrNotFound) {
		t.Errorf("Delete on a broken database = %v, want a database error", err)
	}
}

func TestStoreFileNil(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()

	if err := activities.StoreFile(ctx, database, 1, nil, time.Now()); err != nil {
		t.Fatalf("StoreFile(nil): %v", err)
	}

	var isNull bool
	if err := database.SQL().QueryRowContext(ctx, `SELECT file IS NULL FROM activity_files WHERE activity_id = 1`).Scan(&isNull); err != nil || !isNull {
		t.Errorf("file IS NULL = %v, %v; want true", isNull, err)
	}
}

func TestMarkRejected(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	if err := activities.StoreFile(ctx, database, 2, []byte("zip"), time.Now()); err != nil {
		t.Fatalf("StoreFile: %v", err)
	}

	for _, id := range []int64{1, 2} {
		if err := activities.MarkRejected(ctx, database, id, time.Now()); err != nil {
			t.Fatalf("MarkRejected(%d): %v", id, err)
		}
	}

	var file []byte
	if err := database.SQL().QueryRowContext(ctx, `SELECT file FROM activity_files WHERE activity_id = 1`).Scan(&file); err != nil || file != nil {
		t.Errorf("activity 1 file = %q, %v; want a NULL row", file, err)
	}
	if err := database.SQL().QueryRowContext(ctx, `SELECT file FROM activity_files WHERE activity_id = 2`).Scan(&file); err != nil || string(file) != "zip" {
		t.Errorf("activity 2 file = %q, %v; want the stored file kept", file, err)
	}
	breakDatabase(t, database)
	if err := activities.MarkRejected(ctx, database, 3, time.Now()); err == nil {
		t.Error("MarkRejected succeeded on a broken database")
	}
}

func TestRemoveFile(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	mustUpsert(t, database, run(1, "2026-12-16"))
	if err := activities.ReplaceSplits(ctx, database, 1, []activities.Split{{Index: 1, DistanceM: 1000, DurationS: 300}}); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	if err := activities.StoreFile(ctx, database, 1, []byte("zip"), time.Now()); err != nil {
		t.Fatalf("StoreFile: %v", err)
	}

	if err := activities.RemoveFile(ctx, database, 1); err != nil {
		t.Fatalf("RemoveFile: %v", err)
	}

	if _, _, count := storedFile(t, database, 1); count != 0 {
		t.Errorf("activity_files rows = %d, want 0", count)
	}
	var splitRows int
	var noSplits bool
	query := `SELECT (SELECT COUNT(*) FROM splits WHERE activity_id = 1), no_splits FROM activities WHERE id = 1`
	if err := database.SQL().QueryRowContext(ctx, query).Scan(&splitRows, &noSplits); err != nil || splitRows != 0 || noSplits {
		t.Errorf("splits rows, no_splits = %d, %v, %v; want 0, false", splitRows, noSplits, err)
	}
	if err := activities.RemoveFile(ctx, database, 2); err == nil {
		t.Error("RemoveFile of an unknown activity succeeded")
	}
}
