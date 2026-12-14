package db_test

import (
	"database/sql"
	"errors"
	"maps"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/db"
)

func TestCheckLimit(t *testing.T) {
	for _, limit := range []int{0, -1} {
		if err := db.CheckLimit(limit); err == nil {
			t.Errorf("CheckLimit(%d) = nil, want an error", limit)
		}
	}
	if err := db.CheckLimit(1); err != nil {
		t.Errorf("CheckLimit(1) = %v", err)
	}
}

func TestCountBy(t *testing.T) {
	database := openStore(t)
	conn := database.SQL()
	query := "SELECT value, COUNT(*) FROM (SELECT 'a' AS value UNION ALL SELECT 'a' UNION ALL SELECT 'b') GROUP BY value"

	got, err := db.CountBy(t.Context(), conn, query)
	if err != nil {
		t.Fatalf("CountBy: %v", err)
	}
	if want := map[string]int{"a": 2, "b": 1}; !maps.Equal(got, want) {
		t.Errorf("counts = %v, want %v", got, want)
	}
}

func TestCountByFailures(t *testing.T) {
	database := openStore(t)
	for name, query := range map[string]string{
		"bad query":     "SELECT nothing FROM nowhere",
		"count not int": "SELECT 'a', 'many'",
	} {
		if _, err := db.CountBy(t.Context(), database.SQL(), query); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestInTxRollsBackOnError(t *testing.T) {
	database := openStore(t)
	failure := errors.New("work failed")

	err := database.InTx(t.Context(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(t.Context(), "INSERT INTO chats (title, started_at, last_message_at) VALUES ('t', '', '')"); err != nil {
			t.Fatalf("insert: %v", err)
		}
		return failure
	})

	if !errors.Is(err, failure) {
		t.Errorf("InTx = %v, want the work's error", err)
	}
	conversations, err := chats.Chats(t.Context(), database)
	if err != nil {
		t.Fatalf("Chats: %v", err)
	}
	if len(conversations) != 0 {
		t.Errorf("rolled-back insert kept: %v", conversations)
	}
}

func TestInTxOnClosedDatabase(t *testing.T) {
	database := openStore(t)
	if err := database.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := database.InTx(t.Context(), func(*sql.Tx) error { return nil }); err == nil {
		t.Error("InTx on a closed database: no error")
	}
}
