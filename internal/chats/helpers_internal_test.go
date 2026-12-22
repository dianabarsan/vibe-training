package chats

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// The fault tests (data*_internal_test.go) reach into the database to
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

// writeFault is a store write that must fail once statements of event on
// table fail.
type writeFault struct {
	name         string
	event, table string
	act          func(t *testing.T, database *db.DB) error
}

// checkWriteFaults runs each case against an empty store.
func checkWriteFaults(t *testing.T, tests []writeFault) {
	t.Helper()
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			database := openTestStore(t)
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

// checkCorruptRows runs each case against an empty store.
func checkCorruptRows(t *testing.T, tests []corruptRow) {
	t.Helper()
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			database := openTestStore(t)
			execSQL(t, database, test.corrupt)
			if err := test.read(t, database); err == nil {
				t.Error("succeeded, want error")
			}
		})
	}
}
