package db_test

import (
	"database/sql"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/db"
)

// openAndClose opens the store at path, runs use on it, then closes it.
func openAndClose(t *testing.T, path string, use func(database *db.DB)) {
	t.Helper()
	database, err := db.Open(t.Context(), path, time.UTC)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	use(database)
	if err := database.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestOpenCreatesFolderAndMigrates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "folder", "app.db")
	openAndClose(t, path, func(database *db.DB) {
		if _, _, err := chats.CreateChat(t.Context(), database, "kept", chats.Message{Role: "user", Content: "hello", CreatedAt: time.Now()}); err != nil {
			t.Fatalf("CreateChat after migrate: %v", err)
		}
	})
	info, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("stat folder: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Errorf("folder mode = %o, want 700", perm)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("database file missing: %v", err)
	}
	openAndClose(t, path, func(database *db.DB) {
		conversations, err := chats.GetChats(t.Context(), database)
		if err != nil {
			t.Fatalf("GetChats: %v", err)
		}
		if len(conversations) != 1 || conversations[0].Title != "kept" {
			t.Errorf("data lost on reopen: chats = %v", conversations)
		}
	})
}

func TestOpenUnwritableFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores folder permissions")
	}
	locked := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(locked, 0o500); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	tests := []struct {
		name string
		path string
	}{
		{"file in read-only folder", filepath.Join(locked, "app.db")},
		{"subfolder of read-only folder", filepath.Join(locked, "sub", "app.db")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			database, err := db.Open(t.Context(), test.path, time.UTC)
			if err == nil {
				_ = database.Close() // the test fails anyway; the close error adds nothing
				t.Fatal("Open succeeded, want error")
			}
			if !strings.Contains(err.Error(), test.path) {
				t.Errorf("error %q does not name path %q", err, test.path)
			}
		})
	}
}

func TestOpenRejectsQuestionMarkInPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a?b.db")
	database, err := db.Open(t.Context(), path, time.UTC)
	if err == nil {
		_ = database.Close() // the test fails anyway; the close error adds nothing
		t.Fatal("Open succeeded, want error")
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("error %q does not name path %q", err, path)
	}
}

func TestOpenRejectsAFileThatIsNotADatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")
	if err := os.WriteFile(path, []byte(strings.Repeat("not a database ", 100)), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if database, err := db.Open(t.Context(), path, time.UTC); err == nil {
		_ = database.Close()
		t.Fatal("Open succeeded on a file that is not a database")
	}
}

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
	conversations, err := chats.GetChats(t.Context(), database)
	if err != nil {
		t.Fatalf("GetChats: %v", err)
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
