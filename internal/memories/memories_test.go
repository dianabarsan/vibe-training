package memories_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

func TestDeleteBlockEntryNotFound(t *testing.T) {
	database := openStore(t)
	version := mustAddAboutMe(t, database, "one")
	mustWriteSplit(t, database, version.ID, memories.Memory{Key: "runs", Text: "x"})
	block := blockEntries(t, database)[0]

	if err := memories.DeleteMemory(t.Context(), database, block.ID, memoryAt); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("delete block: err = %v, want ErrNotFound", err)
	}
	if err := memories.DeleteMemory(t.Context(), database, 999, memoryAt); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("delete unknown: err = %v, want ErrNotFound", err)
	}
	if got := blockEntries(t, database); len(got) != 1 || got[0].Text != "x" {
		t.Errorf("block entries = %+v, want unchanged", got)
	}
}

func TestMemoriesReturnDatabaseErrors(t *testing.T) {
	wantDatabaseErrors(t, func(ctx context.Context, database *db.DB) map[string]func() error {
		return map[string]func() error{
			"DeleteMemory": func() error { return memories.DeleteMemory(ctx, database, 1, time.Now()) },
		}
	})
}
