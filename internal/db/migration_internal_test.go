package db

import (
	"database/sql"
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

func TestMigrationGoesDown(t *testing.T) {
	conn := openAtVersion(t, priorVersion)
	if err := migrate(t.Context(), conn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	provider, err := newProvider(conn)
	if err != nil {
		t.Fatalf("newProvider: %v", err)
	}
	if _, err := provider.DownTo(t.Context(), priorVersion); err != nil {
		t.Fatalf("DownTo: %v", err)
	}
	if _, err := conn.ExecContext(t.Context(), "SELECT type_id FROM activities"); err == nil {
		t.Error("type_id still exists after going down")
	}
	if _, err := conn.ExecContext(t.Context(), "SELECT id FROM messages"); err == nil {
		t.Error("messages still exists after going down")
	}
}
