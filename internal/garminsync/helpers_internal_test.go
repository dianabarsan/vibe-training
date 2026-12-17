package garminsync

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/db"
)

// The fault tests (*_queries_internal_test.go) reach into the database to
// break it in ways the public API can't, so the error paths are known to
// report failures instead of hiding them.

func openTestStore(t *testing.T) *db.DB {
	t.Helper()
	database, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), time.FixedZone("test", 2*3600))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return database
}

func execSQL(t *testing.T, database *db.DB, query string) {
	t.Helper()
	if _, err := database.SQL().ExecContext(t.Context(), query); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// failOn makes every statement of the given event on table fail.
func failOn(t *testing.T, database *db.DB, event, table string) {
	t.Helper()
	execSQL(
		t,
		database,
		"CREATE TRIGGER fail_"+event+"_"+table+" BEFORE "+event+" ON "+table+
			" BEGIN SELECT RAISE(ABORT, 'injected failure'); END",
	)
}

func testRun() activities.Activity {
	return activities.Activity{
		ID:         1,
		StartLocal: time.Date(2026, 12, 1, 7, 0, 0, 0, time.UTC),
		Day:        "2026-12-01",
		TypeKey:    "running",
		DistanceM:  5000,
		DurationS:  1500,
		Raw:        json.RawMessage(`{}`),
	}
}

func mustUpsertRun(t *testing.T, database *db.DB, activity activities.Activity) {
	t.Helper()
	if _, err := activities.Upsert(t.Context(), database, activity); err != nil {
		t.Fatalf("activities.Upsert: %v", err)
	}
}

// writeFault is a store write that must fail once statements of event on
// table fail.
type writeFault struct {
	name         string
	event, table string
	act          func(t *testing.T, database *db.DB) error
}

// checkWriteFaults runs each case against a store holding one run with a
// split and a failed splits item.
func checkWriteFaults(t *testing.T, tests []writeFault) {
	t.Helper()
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			database := openTestStore(t)
			mustUpsertRun(t, database, testRun())
			// Delete triggers fire only on existing rows.
			execSQL(t, database, "INSERT INTO splits (activity_id, idx, distance_m, duration_s, avg_hr, partial) VALUES (1, 0, 1000, 300, 0, FALSE)")
			execSQL(t, database, "INSERT INTO sync_failures VALUES ('"+SplitsItem(1)+"', 1, 'HTTP 500')")
			failOn(t, database, test.event, test.table)
			if err := test.act(t, database); err == nil {
				t.Error("succeeded, want error")
			}
		})
	}
}

// corruptRow is a store read that must fail once corrupt has run.
type corruptRow struct {
	name    string
	corrupt string
	read    func(t *testing.T, database *db.DB) error
}

// checkCorruptRows runs each case against a store holding one run.
func checkCorruptRows(t *testing.T, tests []corruptRow) {
	t.Helper()
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			database := openTestStore(t)
			mustUpsertRun(t, database, testRun())
			execSQL(t, database, test.corrupt)
			if err := test.read(t, database); err == nil {
				t.Error("succeeded, want error")
			}
		})
	}
}
