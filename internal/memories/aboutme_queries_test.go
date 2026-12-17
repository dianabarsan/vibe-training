package memories_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

var aboutMeAt = time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)

func mustAddAboutMe(t *testing.T, database *db.DB, text string) memories.AboutMe {
	t.Helper()
	version, err := memories.AddAboutMe(t.Context(), database, text, aboutMeAt)
	if err != nil {
		t.Fatalf("AddAboutMe: %v", err)
	}
	return version
}

func blockEntries(t *testing.T, database *db.DB) []memories.Memory {
	t.Helper()
	all, err := memories.GetMemories(t.Context(), database)
	if err != nil {
		t.Fatalf("GetMemories: %v", err)
	}
	var found []memories.Memory
	for _, memory := range all {
		if memory.Source == memories.SourceBlock {
			found = append(found, memory)
		}
	}
	return found
}

func TestAddAboutMeStartsPending(t *testing.T) {
	database := openStore(t)
	added := mustAddAboutMe(t, database, "I run for fun")

	newest, err := memories.GetNewestAboutMe(t.Context(), database)
	if err != nil {
		t.Fatalf("GetNewestAboutMe: %v", err)
	}
	if newest.ID != added.ID || newest.Text != "I run for fun" || newest.SplitStatus != memories.SplitPending {
		t.Errorf("newest = %+v, want pending version %d", newest, added.ID)
	}
	if newest.SplitError != "" || !newest.CreatedAt.Equal(aboutMeAt) {
		t.Errorf("newest error %q, created %v", newest.SplitError, newest.CreatedAt)
	}
}

func TestGetNewestAboutMeWithoutVersionsIsNotFound(t *testing.T) {
	database := openStore(t)
	if _, err := memories.GetNewestAboutMe(t.Context(), database); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestGetAboutMeVersionsOldestFirst(t *testing.T) {
	database := openStore(t)
	first := mustAddAboutMe(t, database, "one")
	second := mustAddAboutMe(t, database, "two")

	versions, err := memories.GetAboutMeVersions(t.Context(), database)
	if err != nil {
		t.Fatalf("GetAboutMeVersions: %v", err)
	}
	if len(versions) != 2 || versions[0].ID != first.ID || versions[1].ID != second.ID {
		t.Errorf("versions = %+v", versions)
	}
}

func TestAddEmptyAboutMeClearsBlockEntries(t *testing.T) {
	database := openStore(t)
	version := mustAddAboutMe(t, database, "I run")
	if _, err := memories.WriteSplit(t.Context(), database, version.ID, []memories.Memory{{Key: "runs", Text: "runs"}}); err != nil {
		t.Fatalf("WriteSplit: %v", err)
	}

	empty := mustAddAboutMe(t, database, "")

	if empty.SplitStatus != memories.SplitDone {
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
	entries := []memories.Memory{{Key: "runs", Text: "runs"}}

	written, err := memories.WriteSplit(t.Context(), database, older.ID, entries)
	if err != nil || written {
		t.Fatalf("WriteSplit(older) = %v, %v, want false", written, err)
	}
	if got := blockEntries(t, database); len(got) != 0 {
		t.Errorf("rows after stale split = %+v", got)
	}

	written, err = memories.WriteSplit(t.Context(), database, newer.ID, entries)
	if err != nil || !written {
		t.Fatalf("WriteSplit(newer) = %v, %v, want true", written, err)
	}
	got := blockEntries(t, database)
	if len(got) != 1 || got[0].AboutMeID != newer.ID || got[0].Type != memories.TypeFact {
		t.Errorf("rows = %+v, want one fact of version %d", got, newer.ID)
	}
	versions, err := memories.GetAboutMeVersions(t.Context(), database)
	if err != nil {
		t.Fatalf("GetAboutMeVersions: %v", err)
	}
	if versions[0].SplitStatus != memories.SplitPending || versions[1].SplitStatus != memories.SplitDone {
		t.Errorf("statuses = %q, %q", versions[0].SplitStatus, versions[1].SplitStatus)
	}
}

func TestWriteSplitReplacesBlockEntriesOnly(t *testing.T) {
	database := openStore(t)
	conversation, _ := mustCreateChat(t, database)
	remember(t, database, conversation.ID, memories.Memory{Key: "goal", Type: memories.TypeFact, Text: "chat goal"}, "")
	first := mustAddAboutMe(t, database, "one")
	mustWriteSplit(t, database, first.ID, memories.Memory{Key: "goal", Text: "old block goal"}, memories.Memory{Key: "gone", Text: "x"})
	second := mustAddAboutMe(t, database, "two")
	mustWriteSplit(t, database, second.ID, memories.Memory{Key: "goal", Text: "new block goal"})

	all, err := memories.GetMemories(t.Context(), database)
	if err != nil {
		t.Fatalf("GetMemories: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("memories = %+v, want chat goal and new block goal", all)
	}
	if all[0].Source != memories.SourceBlock || all[0].Text != "new block goal" {
		t.Errorf("block entry = %+v", all[0])
	}
	if all[1].Source != memories.SourceChat || all[1].Text != "chat goal" {
		t.Errorf("chat entry = %+v", all[1])
	}
}

func mustWriteSplit(t *testing.T, database *db.DB, versionID int64, entries ...memories.Memory) {
	t.Helper()
	written, err := memories.WriteSplit(t.Context(), database, versionID, entries)
	if err != nil || !written {
		t.Fatalf("WriteSplit = %v, %v", written, err)
	}
}

func TestFailSplitRecordsError(t *testing.T) {
	database := openStore(t)
	version := mustAddAboutMe(t, database, "one")

	failed, err := memories.FailSplit(t.Context(), database, version.ID, errorlog.Error{At: aboutMeAt, Message: "model said no"})
	if err != nil || !failed {
		t.Fatalf("FailSplit = %v, %v", failed, err)
	}

	newest, err := memories.GetNewestAboutMe(t.Context(), database)
	if err != nil {
		t.Fatalf("GetNewestAboutMe: %v", err)
	}
	if newest.SplitStatus != memories.SplitFailed || newest.SplitError != "model said no" {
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

	failed, err := memories.FailSplit(t.Context(), database, older.ID, errorlog.Error{At: aboutMeAt, Message: "late"})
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
	if err := memories.RetrySplit(t.Context(), database); !errors.Is(err, memories.ErrNotFailed) {
		t.Errorf("no versions: err = %v, want ErrNotFailed", err)
	}
	version := mustAddAboutMe(t, database, "one")
	if err := memories.RetrySplit(t.Context(), database); !errors.Is(err, memories.ErrNotFailed) {
		t.Errorf("pending: err = %v, want ErrNotFailed", err)
	}
	if _, err := memories.FailSplit(t.Context(), database, version.ID, errorlog.Error{At: aboutMeAt, Message: "no"}); err != nil {
		t.Fatalf("FailSplit: %v", err)
	}

	if err := memories.RetrySplit(t.Context(), database); err != nil {
		t.Fatalf("RetrySplit: %v", err)
	}
	newest, err := memories.GetNewestAboutMe(t.Context(), database)
	if err != nil {
		t.Fatalf("GetNewestAboutMe: %v", err)
	}
	if newest.SplitStatus != memories.SplitPending || newest.SplitError != "" {
		t.Errorf("newest = %+v, want pending without error", newest)
	}
}

func TestAboutMeQueriesReturnDatabaseErrors(t *testing.T) {
	wantDatabaseErrors(t, func(ctx context.Context, database *db.DB) map[string]func() error {
		return map[string]func() error{
			"AddAboutMe":         func() error { _, err := memories.AddAboutMe(ctx, database, "x", time.Now()); return err },
			"GetNewestAboutMe":   func() error { _, err := memories.GetNewestAboutMe(ctx, database); return err },
			"GetAboutMeVersions": func() error { _, err := memories.GetAboutMeVersions(ctx, database); return err },
			"WriteSplit":         func() error { _, err := memories.WriteSplit(ctx, database, 1, nil); return err },
			"FailSplit": func() error {
				_, err := memories.FailSplit(ctx, database, 1, errorlog.Error{At: time.Now(), Type: "split"})
				return err
			},
			"RetrySplit": func() error { return memories.RetrySplit(ctx, database) },
		}
	})
}
