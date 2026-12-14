package db

import (
	"database/sql"
	"encoding/json"
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	"github.com/pressly/goose/v3"

	"github.com/dianabarsan/vibe-training/internal/errorlog"
)

func TestSyncLogWriteFailuresAreReported(t *testing.T) {
	checkWriteFaults(
		t,
		[]writeFault{
			{
				"failures that can't be cleared",
				"DELETE",
				"sync_failures",
				func(t *testing.T, database *DB) error {
					_, err := database.ClearFailures(t.Context(), "splits:")
					return err
				},
			},
			{
				"failure that can't be recorded",
				"INSERT",
				"sync_failures",
				func(t *testing.T, database *DB) error {
					_, err := database.RecordFailure(t.Context(), "x", "y")
					return err
				},
			},
			{
				"error that can't be recorded",
				"INSERT",
				"errors",
				func(t *testing.T, database *DB) error {
					_, err := errorlog.Add(t.Context(), database.conn, errorlog.Error{Type: "sync"})
					return err
				},
			},
			{
				"sync that can't be started",
				"INSERT",
				"syncs",
				func(t *testing.T, database *DB) error {
					_, err := database.StartSync(t.Context(), "timer", time.Now())
					return err
				},
			},
			{
				"sync that can't be finished",
				"UPDATE",
				"syncs",
				func(t *testing.T, database *DB) error {
					id, err := database.StartSync(t.Context(), "timer", time.Now())
					if err != nil {
						t.Fatalf("StartSync: %v", err)
					}
					return database.FinishSync(t.Context(), id, SyncEnd{EndedAt: time.Now()})
				},
			},
		},
	)
}

func TestCorruptRowsAreReported(t *testing.T) {
	checkCorruptRows(
		t,
		[]corruptRow{
			{
				"bad error time",
				"INSERT INTO errors (at, type) VALUES ('then', 'sync')",
				func(t *testing.T, database *DB) error {
					_, err := errorlog.Recent(t.Context(), database.conn, "sync", 1)
					return err
				},
			},
			{
				"bad sync start",
				"INSERT INTO syncs (started_at, trigger) VALUES ('then', 'timer')",
				func(t *testing.T, database *DB) error {
					_, err := database.Syncs(t.Context(), 1)
					return err
				},
			},
			{
				"bad sync end",
				"INSERT INTO syncs (started_at, ended_at, trigger) VALUES ('', 'then', 'timer')",
				func(t *testing.T, database *DB) error {
					_, err := database.Syncs(t.Context(), 1)
					return err
				},
			},
		},
	)
}

// openAtVersion opens a bare database migrated only up to version.
func openAtVersion(t *testing.T, version int64) *sql.DB {
	t.Helper()
	conn, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	fsys, err := fs.Sub(migrations, "migrations")
	if err != nil {
		t.Fatalf("Sub: %v", err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, conn, fsys)
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatalf("migrate to %d: %v", version, err)
	}
	return conn
}

type movedError struct {
	At, Code, Message, Detail string
	LinkNull                  bool
}

func TestMigrationMovesSyncLogIntoErrors(t *testing.T) {
	conn := openAtVersion(t, 4)
	for _, row := range []string{
		"('2026-12-01T10:00:00.000000000Z', 'throttled', 'health', '', 0, 40, 'rate limited')",
		"('2026-12-01T10:01:00.000000000Z', 'failed', 'splits', 'splits:1', 2, 12, 'HTTP 500')",
		"('2026-12-01T10:02:00.000000000Z', 'failed', 'activities', 'activities:2026-12', 1, 3, '')",
		"('2026-12-01T10:03:00.000000000Z', 'failed', 'health', 'sleep:\"x\"', 1, 5, 'bad')",
		`('2026-12-01T10:04:00.000000000Z', 'failed', 'health', 'a\b"c\', 1, 6, 'slash')`,
	} {
		query := "INSERT INTO sync_log (at, kind, phase, item, attempt, requests_so_far, reason) VALUES " + row
		if _, err := conn.ExecContext(t.Context(), query); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	if err := migrate(t.Context(), conn); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	got := movedErrors(t, conn)
	want := []movedError{
		{"2026-12-01T10:00:00.000000000Z", "throttled", "rate limited", `{"phase":"health","item":"","attempt":0,"requests_so_far":40}`, true},
		{"2026-12-01T10:01:00.000000000Z", "failed", "HTTP 500", `{"phase":"splits","item":"splits:1","attempt":2,"requests_so_far":12}`, true},
		{"2026-12-01T10:02:00.000000000Z", "failed", "", `{"phase":"activities","item":"activities:2026-12","attempt":1,"requests_so_far":3}`, true},
		{"2026-12-01T10:03:00.000000000Z", "failed", "bad", `{"phase":"health","item":"sleep:\"x\"","attempt":1,"requests_so_far":5}`, true},
		{"2026-12-01T10:04:00.000000000Z", "failed", "slash", `{"phase":"health","item":"a\\b\"c\\","attempt":1,"requests_so_far":6}`, true},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d errors, want %d: %+v", len(got), len(want), got)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Errorf("error %d = %+v, want %+v", index, got[index], want[index])
		}
		if !json.Valid([]byte(got[index].Detail)) {
			t.Errorf("error %d detail is not valid JSON: %s", index, got[index].Detail)
		}
	}
	var detail struct{ Item string }
	if err := json.Unmarshal([]byte(got[4].Detail), &detail); err != nil || detail.Item != `a\b"c\` {
		t.Errorf("detail item = %q, %v, want the original back", detail.Item, err)
	}
	if _, err := conn.ExecContext(t.Context(), "SELECT * FROM sync_log"); err == nil {
		t.Error("sync_log still exists after migration")
	}
}

func movedErrors(t *testing.T, conn *sql.DB) []movedError {
	t.Helper()
	rows, err := conn.QueryContext(
		t.Context(),
		`SELECT at, code, message, detail, link_id IS NULL FROM errors WHERE type = 'sync' ORDER BY id`,
	)
	moved, err := ScanAll(rows, err, func(rows *sql.Rows) (row movedError, err error) {
		return row, rows.Scan(&row.At, &row.Code, &row.Message, &row.Detail, &row.LinkNull)
	})
	if err != nil {
		t.Fatalf("read errors: %v", err)
	}
	return moved
}
