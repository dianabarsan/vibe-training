package db

import (
	"database/sql"
	"errors"
	"testing"
	"time"
)

func TestParseTime(t *testing.T) {
	if got, err := ParseTime(""); err != nil || !got.IsZero() {
		t.Errorf("ParseTime(\"\") = %v, %v; want the zero time", got, err)
	}
	moment := time.Date(2026, 12, 9, 10, 0, 0, 5, time.UTC)
	if got, err := ParseTime(FormatTime(moment)); err != nil || !got.Equal(moment) {
		t.Errorf("round trip = %v, %v; want %v", got, err, moment)
	}
	if _, err := ParseTime("yesterday"); err == nil {
		t.Error("ParseTime(\"yesterday\") succeeded")
	}
}

func TestScanAllStopsAtScanError(t *testing.T) {
	database := openTestStore(t)
	failure := errors.New("scan failed")
	rows, err := database.conn.QueryContext(t.Context(), "SELECT 1 UNION ALL SELECT 2")

	_, err = ScanAll(rows, err, func(*sql.Rows) (int, error) { return 0, failure })

	if !errors.Is(err, failure) {
		t.Errorf("ScanAll = %v, want the scan error", err)
	}
}

func TestFormatTimeStoresZeroAsEmpty(t *testing.T) {
	if got := FormatTime(time.Time{}); got != "" {
		t.Errorf("FormatTime(zero) = %q, want \"\"", got)
	}
}

func TestScanAllPassesQueryError(t *testing.T) {
	failure := errors.New("query failed")

	_, err := ScanAll(nil, failure, func(*sql.Rows) (int, error) { return 0, nil })

	if !errors.Is(err, failure) {
		t.Errorf("ScanAll = %v, want the query error", err)
	}
}
