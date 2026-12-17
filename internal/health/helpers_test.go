package health_test

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
)

// base is a fixed time for the fetch tests; stubGarmin ignores the range.
var base = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

// stubGarmin answers the health requests with fixed lists, or with err when
// it is set. Activity requests are not used by health and panic through the
// nil embedded interface.
type stubGarmin struct {
	garminconnector.Garmin
	dailies []garminconnect.DailySummary
	sleep   []garminconnect.Sleep
	hrv     []garminconnect.HRVSummary
	vo2Max  []garminconnect.VO2MaxDay
	err     error
}

func (stub stubGarmin) Dailies(context.Context, time.Time, time.Time) ([]garminconnect.DailySummary, error) {
	return stub.dailies, stub.err
}

func (stub stubGarmin) Sleep(context.Context, time.Time, time.Time) ([]garminconnect.Sleep, error) {
	return stub.sleep, stub.err
}

func (stub stubGarmin) HRV(context.Context, time.Time, time.Time) ([]garminconnect.HRVSummary, error) {
	return stub.hrv, stub.err
}

func (stub stubGarmin) VO2Max(context.Context, time.Time, time.Time) ([]garminconnect.VO2MaxDay, error) {
	return stub.vo2Max, stub.err
}

// viaLibrary returns a library client that answers every request with body
// without touching the network, so test lists are decoded exactly as
// Garmin's are.
func viaLibrary(body string) *garminconnect.Client {
	answer := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    request,
		}, nil
	})
	return garminconnect.New(
		garminconnect.WithTokenSource(staticToken{}),
		garminconnect.WithHTTPClient(&http.Client{Transport: answer}),
	)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (roundTrip roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return roundTrip(request)
}

// staticToken is a token source that never calls Garmin.
type staticToken struct{}

func (staticToken) AccessToken(context.Context) (string, error) { return "token", nil }

// openStore opens a fresh database in a temporary folder and closes it after
// the test.
func openStore(t *testing.T) *db.DB {
	t.Helper()
	database, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), time.UTC)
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

// breakDatabase drops every table of database, so each query fails with the
// database's own "no such table" error.
func breakDatabase(t *testing.T, database *db.DB) {
	t.Helper()
	rows, err := database.SQL().QueryContext(t.Context(),
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan table name: %v", err)
		}
		tables = append(tables, name)
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("close rows: %v", err)
	}
	if _, err := database.SQL().ExecContext(t.Context(), "PRAGMA foreign_keys = OFF"); err != nil {
		t.Fatalf("foreign keys off: %v", err)
	}
	for _, table := range tables {
		if _, err := database.SQL().ExecContext(t.Context(), "DROP TABLE "+table); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
	}
}

// wantDatabaseErrors runs each call of calls against a broken database and
// checks it hands back the database's own error instead of hiding it or
// failing some other way.
func wantDatabaseErrors(t *testing.T, calls func(ctx context.Context, database *db.DB) map[string]func() error) {
	t.Helper()
	database := openStore(t)
	breakDatabase(t, database)
	for name, call := range calls(t.Context(), database) {
		if err := call(); err == nil || !strings.Contains(err.Error(), "no such table") {
			t.Errorf("%s = %v, want the database's \"no such table\" error", name, err)
		}
	}
}
