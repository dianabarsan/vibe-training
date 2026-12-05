package store

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

// The fault tests (*_internal_test.go) reach into the database to break it
// in ways the public API can't, so the error paths are known to report
// failures instead of hiding them.

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return s
}

func execSQL(t *testing.T, s *Store, query string) {
	t.Helper()
	if _, err := s.db.ExecContext(t.Context(), query); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// failOn makes every statement of the given event on table fail.
func failOn(t *testing.T, s *Store, event, table string) {
	t.Helper()
	execSQL(t, s, "CREATE TRIGGER fail_"+event+"_"+table+" BEFORE "+event+" ON "+table+
		" BEGIN SELECT RAISE(ABORT, 'injected failure'); END")
}

func testRun(id int64) Activity {
	return Activity{
		ID: id, StartLocal: time.Date(2026, 12, 1, 7, 0, 0, 0, time.UTC), Day: "2026-12-01",
		TypeKey: "running", DistanceM: 5000, DurationS: 1500, Raw: json.RawMessage(`{}`),
	}
}

func mustUpsertRun(t *testing.T, s *Store, a Activity) {
	t.Helper()
	if _, err := s.UpsertActivity(t.Context(), a); err != nil {
		t.Fatalf("UpsertActivity: %v", err)
	}
}

// writeFault is a store write that must fail once statements of event on
// table fail.
type writeFault struct {
	name         string
	event, table string
	act          func(t *testing.T, s *Store) error
}

// checkWriteFaults runs each case against a store holding one run with a
// split and a failed splits item.
func checkWriteFaults(t *testing.T, tests []writeFault) {
	t.Helper()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := openTestStore(t)
			mustUpsertRun(t, s, testRun(1))
			// Delete triggers fire only on existing rows.
			execSQL(t, s, "INSERT INTO splits VALUES (1, 0, 1000, 300, 0, FALSE)")
			execSQL(t, s, "INSERT INTO sync_failures VALUES ('"+SplitsItem(1)+"', 1, 'HTTP 500')")
			failOn(t, s, tt.event, tt.table)
			if err := tt.act(t, s); err == nil {
				t.Error("succeeded, want error")
			}
		})
	}
}

// corruptRow is a store read that must fail once corrupt has run.
type corruptRow struct {
	name    string
	corrupt string
	read    func(t *testing.T, s *Store) error
}

// checkCorruptRows runs each case against a store holding one run.
func checkCorruptRows(t *testing.T, tests []corruptRow) {
	t.Helper()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := openTestStore(t)
			mustUpsertRun(t, s, testRun(1))
			execSQL(t, s, tt.corrupt)
			if err := tt.read(t, s); err == nil {
				t.Error("succeeded, want error")
			}
		})
	}
}
