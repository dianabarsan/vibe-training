package db

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// priorVersion is the schema version before the activity types backfill.
const priorVersion = 5

func insertOldActivity(t *testing.T, conn *sql.DB, id int64, typeKey, raw string) {
	t.Helper()
	_, err := conn.ExecContext(
		t.Context(),
		`
		INSERT INTO activities (id, start_local, day, type_key, name, distance_m, duration_s, avg_hr, raw)
		VALUES (?, '2026-12-01T07:00:00Z', '2026-12-01', ?, 'x', 1, 1, 1, ?)`,
		id,
		typeKey,
		raw,
	)
	if err != nil {
		t.Fatalf("insert activity %d: %v", id, err)
	}
}

func TestMigrationFillsParentType(t *testing.T) {
	conn := openAtVersion(t, priorVersion)
	insertOldActivity(
		t,
		conn,
		1,
		"running",
		`{
  "activityType": {
    "typeId": 1,
    "parentTypeId": 17
  }
}`,
	)
	insertOldActivity(
		t,
		conn,
		2,
		"trail_running",
		`{
  "activityType": {
    "typeId": 6,
    "parentTypeId": 1
  }
}`,
	)
	insertOldActivity(
		t,
		conn,
		3,
		"strength_training",
		`{
  "activityType": {
    "typeId": 13,
    "parentTypeId": 29
  }
}`,
	)
	insertOldActivity(t, conn, 4, "other", `{"activityId":4}`)
	if err := migrate(t.Context(), conn); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	want := map[int64]struct {
		typeID, parentID int64
		parentKey        string
	}{
		1: {1, 17, ""},
		2: {6, 1, "running"},
		3: {13, 29, ""},
		4: {0, 0, ""},
	}
	for id, expected := range want {
		var typeID, parentID int64
		var parentKey string
		err := conn.QueryRowContext(
			t.Context(),
			`SELECT type_id, parent_type_id, parent_type_key FROM activities WHERE id = ?`,
			id,
		).Scan(&typeID, &parentID, &parentKey)
		if err != nil {
			t.Fatalf("select %d: %v", id, err)
		}
		if typeID != expected.typeID || parentID != expected.parentID || parentKey != expected.parentKey {
			t.Errorf(
				"activity %d = (%d, %d, %q), want (%d, %d, %q)",
				id,
				typeID,
				parentID,
				parentKey,
				expected.typeID,
				expected.parentID,
				expected.parentKey,
			)
		}
	}
}

func TestMigrationRejectsBadRawJSON(t *testing.T) {
	conn := openAtVersion(t, priorVersion)
	insertOldActivity(t, conn, 1, "running", `not json`)
	if err := migrate(t.Context(), conn); err == nil {
		t.Error("migrate succeeded on a raw value that is not JSON")
	}
}

// openAtVersion opens a bare database migrated only up to version.
func openAtVersion(t *testing.T, version int64) *sql.DB {
	t.Helper()
	conn, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	provider, err := newProvider(conn)
	if err != nil {
		t.Fatalf("newProvider: %v", err)
	}
	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatalf("migrate to %d: %v", version, err)
	}
	return conn
}

// migrateTo migrates conn up to version, for tests of a migration that a
// later one changes again.
func migrateTo(t *testing.T, conn *sql.DB, version int64) {
	t.Helper()
	provider, err := newProvider(conn)
	if err != nil {
		t.Fatalf("newProvider: %v", err)
	}
	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatalf("migrate to %d: %v", version, err)
	}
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
	migrateTo(t, conn, 5)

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

func TestMigrationFailsWhenActivityTypesCannotBeWritten(t *testing.T) {
	for _, column := range []string{"type_id", "parent_type_key"} {
		t.Run(column, func(t *testing.T) {
			conn := openAtVersion(t, priorVersion)
			insertOldActivity(t, conn, 1, "running", `{"activityType": {"typeId": 1, "parentTypeId": 17}}`)
			if _, err := conn.ExecContext(
				t.Context(),
				"CREATE TRIGGER no_updates BEFORE UPDATE OF "+column+" ON activities BEGIN SELECT RAISE(ABORT, 'no updates'); END",
			); err != nil {
				t.Fatalf("create trigger: %v", err)
			}

			if err := migrate(t.Context(), conn); err == nil {
				t.Errorf("migrate succeeded though %s could not be written", column)
			}
		})
	}
}

func TestMigrationFailsWhenActivitiesCannotBeRead(t *testing.T) {
	conn := openAtVersion(t, priorVersion)
	if _, err := conn.ExecContext(t.Context(), "ALTER TABLE activities RENAME COLUMN raw TO raw_gone"); err != nil {
		t.Fatalf("rename raw: %v", err)
	}

	if err := migrate(t.Context(), conn); err == nil {
		t.Error("migrate succeeded though activities could not be read")
	}
}

// kindTables are the tables whose kind column became type in version 11, with
// the row each test stores before the upgrade.
var kindTables = []struct{ table, renamed, insert, value string }{
	{"health_days", "health_days", "INSERT INTO health_days (kind, day, raw) VALUES ('sleep', '2026-12-01', '{}')", "sleep"},
	{"refused_kinds", "refused_health_types", "INSERT INTO refused_kinds (kind, from_day) VALUES ('hrv', '2026-11-01')", "hrv"},
	{"memories", "memories", "INSERT INTO memories (key, kind, source, text) VALUES ('k', 'fact', 'chat', 't')", "fact"},
	{"memory_archive", "memory_archive", "INSERT INTO memory_archive (key, kind, source, text, archived_at, archived_by) VALUES ('k', 'coach_note', 'chat', 't', 'x', 'user')", "coach_note"},
	{"documents", "documents", "INSERT INTO documents (kind, text, link_id) VALUES ('user_message', 't', 1)", "user_message"},
}

func TestMigrationRenamesKindToType(t *testing.T) {
	conn := openAtVersion(t, 10)
	for _, table := range kindTables {
		if _, err := conn.ExecContext(t.Context(), table.insert); err != nil {
			t.Fatalf("%s: %v", table.insert, err)
		}
	}
	migrateTo(t, conn, 11)

	for _, table := range kindTables {
		var value string
		if err := conn.QueryRowContext(t.Context(), "SELECT type FROM "+table.renamed).Scan(&value); err != nil {
			t.Errorf("%s: %v", table.renamed, err)
		} else if value != table.value {
			t.Errorf("%s.type = %q, want %q", table.renamed, value, table.value)
		}
	}
	if _, err := conn.ExecContext(t.Context(), "SELECT kind FROM documents"); err == nil {
		t.Error("documents.kind still exists")
	}
	if !hasIndex(t, conn, "documents_type_date") || hasIndex(t, conn, "documents_kind_date") {
		t.Error("want index documents_type_date in place of documents_kind_date")
	}
}

// hasIndex reports whether the database has an index called name.
func hasIndex(t *testing.T, conn *sql.DB, name string) bool {
	t.Helper()
	var count int
	query := "SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?"
	if err := conn.QueryRowContext(t.Context(), query, name).Scan(&count); err != nil {
		t.Fatalf("look up index %s: %v", name, err)
	}
	return count == 1
}

func TestMigrationSyncLog(t *testing.T) {
	conn := openAtVersion(t, 11)
	if _, err := conn.ExecContext(
		t.Context(),
		"INSERT INTO syncs (started_at, trigger) VALUES ('2026-12-18T08:00:00.000000000Z', 'app_open')",
	); err != nil {
		t.Fatalf("insert sync: %v", err)
	}

	if err := migrate(t.Context(), conn); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var trigger string
	var catchup bool
	if err := conn.QueryRowContext(t.Context(), "SELECT trigger, catchup FROM sync_log").Scan(&trigger, &catchup); err != nil {
		t.Fatalf("read sync_log: %v", err)
	}
	if trigger != "app_open" || catchup {
		t.Errorf("sync_log row = (%q, %v), want (\"app_open\", false)", trigger, catchup)
	}
	for _, statement := range []string{
		"INSERT INTO sync_log_detail (sync_id, item_type) VALUES (1, 'sleep')",
		"INSERT INTO fetch_history (fetch_history_id, item_type, from_day, to_day, checkpoint) VALUES (1766000000000, 'sleep', '2026-01-01', '2026-12-18', '2026-01-01')",
		"INSERT INTO fetch_history (fetch_history_id, item_type, from_day, to_day, checkpoint) VALUES (1766000001000, 'sleep', '2026-02-01', '2026-12-18', '2026-02-01')",
	} {
		if _, err := conn.ExecContext(t.Context(), statement); err != nil {
			t.Errorf("%s: %v", statement, err)
		}
	}
	var nullEnds int
	if err := conn.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM fetch_history WHERE ended_at IS NULL").Scan(&nullEnds); err != nil || nullEnds != 2 {
		t.Errorf("fetch_history rows with NULL ended_at = %d, %v; want 2", nullEnds, err)
	}
	duplicate := "INSERT INTO fetch_history (fetch_history_id, item_type, from_day, to_day, checkpoint) VALUES (1766000000000, 'sleep', '2026-03-01', '2026-12-18', '2026-03-01')"
	if _, err := conn.ExecContext(t.Context(), duplicate); err == nil {
		t.Error("a second row for the same fetch_history_id and item_type was accepted")
	}
	var success, retry bool
	if err := conn.QueryRowContext(t.Context(), "SELECT success, retry FROM sync_log_detail").Scan(&success, &retry); err != nil {
		t.Fatalf("read sync_log_detail: %v", err)
	}
	if success || retry {
		t.Errorf("sync_log_detail defaults = (%v, %v), want (false, false)", success, retry)
	}
	if !hasIndex(t, conn, "sync_log_started_at") || hasIndex(t, conn, "syncs_started_at") {
		t.Error("want index sync_log_started_at in place of syncs_started_at")
	}
	for _, table := range []string{"syncs", "sync_progress", "sync_failures", "refused_health_types"} {
		_, err := conn.ExecContext(t.Context(), "SELECT 1 FROM "+table)
		if err == nil || !strings.Contains(err.Error(), "no such table") {
			t.Errorf("SELECT from %s: err = %v, want no such table", table, err)
		}
	}
}

func TestMigrationActivityFiles(t *testing.T) {
	conn := openAtVersion(t, 12)
	if err := migrate(t.Context(), conn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for _, statement := range []string{
		"INSERT INTO activities (id, start_local, day, type_key, name, distance_m, duration_s, avg_hr, raw) VALUES (1, '2026-12-16T10:39:49+02:00', '2026-12-16', 'running', 'Run', 11256, 3632, 172, '{}')",
		"INSERT INTO activity_files (activity_id, file, downloaded_at) VALUES (1, X'504B', '2026-12-22T10:00:00.000000000Z')",
		"DELETE FROM activities WHERE id = 1",
	} {
		if _, err := conn.ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	var count int
	if err := conn.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM activity_files").Scan(&count); err != nil || count != 1 {
		t.Errorf("activity_files rows after deleting the run = %d, %v; want 1", count, err)
	}
}

func TestMigrationActivityFilesNullFile(t *testing.T) {
	conn := openAtVersion(t, 13)
	for _, statement := range []string{
		"INSERT INTO activity_files (activity_id, file, downloaded_at) VALUES (1, X'504B', '2026-12-22T10:00:00.000000000Z')",
	} {
		if _, err := conn.ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	if err := migrate(t.Context(), conn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := conn.ExecContext(t.Context(), "INSERT INTO activity_files (activity_id, file, downloaded_at) VALUES (2, NULL, '2026-12-22T11:00:00.000000000Z')"); err != nil {
		t.Errorf("insert a NULL file: %v", err)
	}
	var file []byte
	if err := conn.QueryRowContext(t.Context(), "SELECT file FROM activity_files WHERE activity_id = 1").Scan(&file); err != nil || string(file) != "PK" {
		t.Errorf("kept file = %q, %v; want PK", file, err)
	}
}
