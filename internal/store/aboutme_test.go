package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/store"
)

var aboutMeAt = time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)

func mustAddAboutMe(t *testing.T, db *store.Store, text string) store.AboutMe {
	t.Helper()
	version, err := db.AddAboutMe(t.Context(), text, aboutMeAt)
	if err != nil {
		t.Fatalf("AddAboutMe: %v", err)
	}
	return version
}

func blockEntries(t *testing.T, db *store.Store) []store.Memory {
	t.Helper()
	all, err := db.Memories(t.Context())
	if err != nil {
		t.Fatalf("Memories: %v", err)
	}
	var found []store.Memory
	for _, memory := range all {
		if memory.Source == store.SourceBlock {
			found = append(found, memory)
		}
	}
	return found
}

func TestAddAboutMeStartsPending(t *testing.T) {
	db := openStore(t)
	added := mustAddAboutMe(t, db, "I run for fun")

	newest, err := db.NewestAboutMe(t.Context())
	if err != nil {
		t.Fatalf("NewestAboutMe: %v", err)
	}
	if newest.ID != added.ID || newest.Text != "I run for fun" || newest.SplitStatus != store.SplitPending {
		t.Errorf("newest = %+v, want pending version %d", newest, added.ID)
	}
	if newest.SplitError != "" || !newest.CreatedAt.Equal(aboutMeAt) {
		t.Errorf("newest error %q, created %v", newest.SplitError, newest.CreatedAt)
	}
}

func TestNewestAboutMeWithoutVersionsIsNotFound(t *testing.T) {
	db := openStore(t)
	if _, err := db.NewestAboutMe(t.Context()); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestAboutMeVersionsOldestFirst(t *testing.T) {
	db := openStore(t)
	first := mustAddAboutMe(t, db, "one")
	second := mustAddAboutMe(t, db, "two")

	versions, err := db.AboutMeVersions(t.Context())
	if err != nil {
		t.Fatalf("AboutMeVersions: %v", err)
	}
	if len(versions) != 2 || versions[0].ID != first.ID || versions[1].ID != second.ID {
		t.Errorf("versions = %+v", versions)
	}
}

func TestAddEmptyAboutMeClearsBlockEntries(t *testing.T) {
	db := openStore(t)
	version := mustAddAboutMe(t, db, "I run")
	if _, err := db.WriteSplit(t.Context(), version.ID, []store.Memory{{Key: "runs", Text: "runs"}}); err != nil {
		t.Fatalf("WriteSplit: %v", err)
	}

	empty := mustAddAboutMe(t, db, "")

	if empty.SplitStatus != store.SplitDone {
		t.Errorf("status = %q, want done", empty.SplitStatus)
	}
	if got := blockEntries(t, db); len(got) != 0 {
		t.Errorf("block entries = %+v, want none", got)
	}
}

func TestWriteSplitOnlyNewest(t *testing.T) {
	db := openStore(t)
	older := mustAddAboutMe(t, db, "one")
	newer := mustAddAboutMe(t, db, "two")
	entries := []store.Memory{{Key: "runs", Text: "runs"}}

	written, err := db.WriteSplit(t.Context(), older.ID, entries)
	if err != nil || written {
		t.Fatalf("WriteSplit(older) = %v, %v, want false", written, err)
	}
	if got := blockEntries(t, db); len(got) != 0 {
		t.Errorf("rows after stale split = %+v", got)
	}

	written, err = db.WriteSplit(t.Context(), newer.ID, entries)
	if err != nil || !written {
		t.Fatalf("WriteSplit(newer) = %v, %v, want true", written, err)
	}
	got := blockEntries(t, db)
	if len(got) != 1 || got[0].AboutMeID != newer.ID || got[0].Kind != store.KindFact {
		t.Errorf("rows = %+v, want one fact of version %d", got, newer.ID)
	}
	versions, err := db.AboutMeVersions(t.Context())
	if err != nil {
		t.Fatalf("AboutMeVersions: %v", err)
	}
	if versions[0].SplitStatus != store.SplitPending || versions[1].SplitStatus != store.SplitDone {
		t.Errorf("statuses = %q, %q", versions[0].SplitStatus, versions[1].SplitStatus)
	}
}

func TestWriteSplitReplacesBlockEntriesOnly(t *testing.T) {
	db := openStore(t)
	chat, _ := mustCreateChat(t, db, "t")
	remember(t, db, chat.ID, store.Memory{Key: "goal", Kind: store.KindFact, Text: "chat goal"}, "")
	first := mustAddAboutMe(t, db, "one")
	mustWriteSplit(t, db, first.ID, store.Memory{Key: "goal", Text: "old block goal"}, store.Memory{Key: "gone", Text: "x"})
	second := mustAddAboutMe(t, db, "two")
	mustWriteSplit(t, db, second.ID, store.Memory{Key: "goal", Text: "new block goal"})

	all, err := db.Memories(t.Context())
	if err != nil {
		t.Fatalf("Memories: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("memories = %+v, want chat goal and new block goal", all)
	}
	if all[0].Source != store.SourceBlock || all[0].Text != "new block goal" {
		t.Errorf("block entry = %+v", all[0])
	}
	if all[1].Source != store.SourceChat || all[1].Text != "chat goal" {
		t.Errorf("chat entry = %+v", all[1])
	}
}

func mustWriteSplit(t *testing.T, db *store.Store, versionID int64, entries ...store.Memory) {
	t.Helper()
	written, err := db.WriteSplit(t.Context(), versionID, entries)
	if err != nil || !written {
		t.Fatalf("WriteSplit = %v, %v", written, err)
	}
}

func TestFailSplitRecordsError(t *testing.T) {
	db := openStore(t)
	version := mustAddAboutMe(t, db, "one")

	failed, err := db.FailSplit(t.Context(), version.ID, store.Error{At: aboutMeAt, Message: "model said no"})
	if err != nil || !failed {
		t.Fatalf("FailSplit = %v, %v", failed, err)
	}

	newest, err := db.NewestAboutMe(t.Context())
	if err != nil {
		t.Fatalf("NewestAboutMe: %v", err)
	}
	if newest.SplitStatus != store.SplitFailed || newest.SplitError != "model said no" {
		t.Errorf("newest = %+v", newest)
	}
	recorded, err := db.Errors(t.Context(), "model", 10)
	if err != nil {
		t.Fatalf("Errors: %v", err)
	}
	if len(recorded) != 1 || recorded[0].LinkID != version.ID {
		t.Errorf("errors = %+v, want one linked to version %d", recorded, version.ID)
	}
}

func TestFailSplitOnlyNewest(t *testing.T) {
	db := openStore(t)
	older := mustAddAboutMe(t, db, "one")
	mustAddAboutMe(t, db, "two")

	failed, err := db.FailSplit(t.Context(), older.ID, store.Error{At: aboutMeAt, Message: "late"})
	if err != nil || failed {
		t.Fatalf("FailSplit(older) = %v, %v, want false", failed, err)
	}
	recorded, err := db.Errors(t.Context(), "model", 10)
	if err != nil {
		t.Fatalf("Errors: %v", err)
	}
	if len(recorded) != 0 {
		t.Errorf("errors = %+v, want none", recorded)
	}
}

func TestRetrySplit(t *testing.T) {
	db := openStore(t)
	if err := db.RetrySplit(t.Context()); !errors.Is(err, store.ErrNotFailed) {
		t.Errorf("no versions: err = %v, want ErrNotFailed", err)
	}
	version := mustAddAboutMe(t, db, "one")
	if err := db.RetrySplit(t.Context()); !errors.Is(err, store.ErrNotFailed) {
		t.Errorf("pending: err = %v, want ErrNotFailed", err)
	}
	if _, err := db.FailSplit(t.Context(), version.ID, store.Error{At: aboutMeAt, Message: "no"}); err != nil {
		t.Fatalf("FailSplit: %v", err)
	}

	if err := db.RetrySplit(t.Context()); err != nil {
		t.Fatalf("RetrySplit: %v", err)
	}
	newest, err := db.NewestAboutMe(t.Context())
	if err != nil {
		t.Fatalf("NewestAboutMe: %v", err)
	}
	if newest.SplitStatus != store.SplitPending || newest.SplitError != "" {
		t.Errorf("newest = %+v, want pending without error", newest)
	}
}
