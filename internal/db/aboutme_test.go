package db_test

import (
	"errors"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
)

var aboutMeAt = time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)

func mustAddAboutMe(t *testing.T, database *db.DB, text string) db.AboutMe {
	t.Helper()
	version, err := database.AddAboutMe(t.Context(), text, aboutMeAt)
	if err != nil {
		t.Fatalf("AddAboutMe: %v", err)
	}
	return version
}

func blockEntries(t *testing.T, database *db.DB) []db.Memory {
	t.Helper()
	all, err := database.Memories(t.Context())
	if err != nil {
		t.Fatalf("Memories: %v", err)
	}
	var found []db.Memory
	for _, memory := range all {
		if memory.Source == db.SourceBlock {
			found = append(found, memory)
		}
	}
	return found
}

func TestAddAboutMeStartsPending(t *testing.T) {
	database := openStore(t)
	added := mustAddAboutMe(t, database, "I run for fun")

	newest, err := database.NewestAboutMe(t.Context())
	if err != nil {
		t.Fatalf("NewestAboutMe: %v", err)
	}
	if newest.ID != added.ID || newest.Text != "I run for fun" || newest.SplitStatus != db.SplitPending {
		t.Errorf("newest = %+v, want pending version %d", newest, added.ID)
	}
	if newest.SplitError != "" || !newest.CreatedAt.Equal(aboutMeAt) {
		t.Errorf("newest error %q, created %v", newest.SplitError, newest.CreatedAt)
	}
}

func TestNewestAboutMeWithoutVersionsIsNotFound(t *testing.T) {
	database := openStore(t)
	if _, err := database.NewestAboutMe(t.Context()); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestAboutMeVersionsOldestFirst(t *testing.T) {
	database := openStore(t)
	first := mustAddAboutMe(t, database, "one")
	second := mustAddAboutMe(t, database, "two")

	versions, err := database.AboutMeVersions(t.Context())
	if err != nil {
		t.Fatalf("AboutMeVersions: %v", err)
	}
	if len(versions) != 2 || versions[0].ID != first.ID || versions[1].ID != second.ID {
		t.Errorf("versions = %+v", versions)
	}
}

func TestAddEmptyAboutMeClearsBlockEntries(t *testing.T) {
	database := openStore(t)
	version := mustAddAboutMe(t, database, "I run")
	if _, err := database.WriteSplit(t.Context(), version.ID, []db.Memory{{Key: "runs", Text: "runs"}}); err != nil {
		t.Fatalf("WriteSplit: %v", err)
	}

	empty := mustAddAboutMe(t, database, "")

	if empty.SplitStatus != db.SplitDone {
		t.Errorf("status = %q, want done", empty.SplitStatus)
	}
	if got := blockEntries(t, database); len(got) != 0 {
		t.Errorf("block entries = %+v, want none", got)
	}
}

func TestWriteSplitOnlyNewest(t *testing.T) {
	database := openStore(t)
	older := mustAddAboutMe(t, database, "one")
	newer := mustAddAboutMe(t, database, "two")
	entries := []db.Memory{{Key: "runs", Text: "runs"}}

	written, err := database.WriteSplit(t.Context(), older.ID, entries)
	if err != nil || written {
		t.Fatalf("WriteSplit(older) = %v, %v, want false", written, err)
	}
	if got := blockEntries(t, database); len(got) != 0 {
		t.Errorf("rows after stale split = %+v", got)
	}

	written, err = database.WriteSplit(t.Context(), newer.ID, entries)
	if err != nil || !written {
		t.Fatalf("WriteSplit(newer) = %v, %v, want true", written, err)
	}
	got := blockEntries(t, database)
	if len(got) != 1 || got[0].AboutMeID != newer.ID || got[0].Kind != db.KindFact {
		t.Errorf("rows = %+v, want one fact of version %d", got, newer.ID)
	}
	versions, err := database.AboutMeVersions(t.Context())
	if err != nil {
		t.Fatalf("AboutMeVersions: %v", err)
	}
	if versions[0].SplitStatus != db.SplitPending || versions[1].SplitStatus != db.SplitDone {
		t.Errorf("statuses = %q, %q", versions[0].SplitStatus, versions[1].SplitStatus)
	}
}

func TestWriteSplitReplacesBlockEntriesOnly(t *testing.T) {
	database := openStore(t)
	chat, _ := mustCreateChat(t, database, "t")
	remember(t, database, chat.ID, db.Memory{Key: "goal", Kind: db.KindFact, Text: "chat goal"}, "")
	first := mustAddAboutMe(t, database, "one")
	mustWriteSplit(t, database, first.ID, db.Memory{Key: "goal", Text: "old block goal"}, db.Memory{Key: "gone", Text: "x"})
	second := mustAddAboutMe(t, database, "two")
	mustWriteSplit(t, database, second.ID, db.Memory{Key: "goal", Text: "new block goal"})

	all, err := database.Memories(t.Context())
	if err != nil {
		t.Fatalf("Memories: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("memories = %+v, want chat goal and new block goal", all)
	}
	if all[0].Source != db.SourceBlock || all[0].Text != "new block goal" {
		t.Errorf("block entry = %+v", all[0])
	}
	if all[1].Source != db.SourceChat || all[1].Text != "chat goal" {
		t.Errorf("chat entry = %+v", all[1])
	}
}

func mustWriteSplit(t *testing.T, database *db.DB, versionID int64, entries ...db.Memory) {
	t.Helper()
	written, err := database.WriteSplit(t.Context(), versionID, entries)
	if err != nil || !written {
		t.Fatalf("WriteSplit = %v, %v", written, err)
	}
}

func TestFailSplitRecordsError(t *testing.T) {
	database := openStore(t)
	version := mustAddAboutMe(t, database, "one")

	failed, err := database.FailSplit(t.Context(), version.ID, errorlog.Error{At: aboutMeAt, Message: "model said no"})
	if err != nil || !failed {
		t.Fatalf("FailSplit = %v, %v", failed, err)
	}

	newest, err := database.NewestAboutMe(t.Context())
	if err != nil {
		t.Fatalf("NewestAboutMe: %v", err)
	}
	if newest.SplitStatus != db.SplitFailed || newest.SplitError != "model said no" {
		t.Errorf("newest = %+v", newest)
	}
	recorded, err := errorlog.Recent(t.Context(), database.SQL(), "model", 10)
	if err != nil {
		t.Fatalf("Errors: %v", err)
	}
	if len(recorded) != 1 || recorded[0].LinkID != version.ID {
		t.Errorf("errors = %+v, want one linked to version %d", recorded, version.ID)
	}
}

func TestFailSplitOnlyNewest(t *testing.T) {
	database := openStore(t)
	older := mustAddAboutMe(t, database, "one")
	mustAddAboutMe(t, database, "two")

	failed, err := database.FailSplit(t.Context(), older.ID, errorlog.Error{At: aboutMeAt, Message: "late"})
	if err != nil || failed {
		t.Fatalf("FailSplit(older) = %v, %v, want false", failed, err)
	}
	recorded, err := errorlog.Recent(t.Context(), database.SQL(), "model", 10)
	if err != nil {
		t.Fatalf("Errors: %v", err)
	}
	if len(recorded) != 0 {
		t.Errorf("errors = %+v, want none", recorded)
	}
}

func TestRetrySplit(t *testing.T) {
	database := openStore(t)
	if err := database.RetrySplit(t.Context()); !errors.Is(err, db.ErrNotFailed) {
		t.Errorf("no versions: err = %v, want ErrNotFailed", err)
	}
	version := mustAddAboutMe(t, database, "one")
	if err := database.RetrySplit(t.Context()); !errors.Is(err, db.ErrNotFailed) {
		t.Errorf("pending: err = %v, want ErrNotFailed", err)
	}
	if _, err := database.FailSplit(t.Context(), version.ID, errorlog.Error{At: aboutMeAt, Message: "no"}); err != nil {
		t.Fatalf("FailSplit: %v", err)
	}

	if err := database.RetrySplit(t.Context()); err != nil {
		t.Fatalf("RetrySplit: %v", err)
	}
	newest, err := database.NewestAboutMe(t.Context())
	if err != nil {
		t.Fatalf("NewestAboutMe: %v", err)
	}
	if newest.SplitStatus != db.SplitPending || newest.SplitError != "" {
		t.Errorf("newest = %+v, want pending without error", newest)
	}
}
