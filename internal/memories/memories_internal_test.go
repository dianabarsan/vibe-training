package memories

import (
	"testing"

	"github.com/dianabarsan/vibe-training/internal/db"
)

func TestDeleteMemoryArchives(t *testing.T) {
	database := openTestStore(t)
	seedChatEntry(t, database, "goal", "10k")
	entries, err := GetMemories(t.Context(), database)
	if err != nil {
		t.Fatalf("GetMemories: %v", err)
	}

	if err := DeleteMemory(t.Context(), database, entries[0].ID, archiveAt); err != nil {
		t.Fatalf("DeleteMemory: %v", err)
	}

	rows := archiveRows(t, database)
	if len(rows) != 1 || rows[0].text != "10k" || rows[0].by != "me" || rows[0].reason != "" || rows[0].replacedBy.Valid {
		t.Errorf("archive = %+v", rows)
	}
	if all, err := GetMemories(t.Context(), database); err != nil || len(all) != 0 {
		t.Errorf("memories = %+v, %v, want none", all, err)
	}
}

func TestDeleteMemoryFailuresAreReported(t *testing.T) {
	checkWriteFaults(
		t,
		[]writeFault{
			{
				"entry that can't be deleted",
				"DELETE",
				"memories",
				func(t *testing.T, database *db.DB) error {
					seedChatEntry(t, database, "k", "x")
					return DeleteMemory(t.Context(), database, 1, archiveAt)
				},
			},
		},
	)
}
