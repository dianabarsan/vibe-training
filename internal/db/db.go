// Package store keeps Garmin data and sync state in SQLite.
//
// The SQL is kept to what Postgres also accepts, so a later move stays easy.
// Times are stored as TEXT in fixed-width RFC 3339 (so they sort as text) and
// days as TEXT YYYY-MM-DD.
package db

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // registers the "sqlite" database/sql driver
)

//go:embed migrations/*.sql
var migrations embed.FS

const (
	// busyTimeoutMS is how long a connection waits for another one's write
	// lock before giving up.
	busyTimeoutMS = 5000
	// timeLayout is fixed-width UTC, so stored instants sort as text.
	timeLayout = "2006-01-02T15:04:05.000000000Z"
	// localLayout keeps the wall clock and its offset of a local start time.
	localLayout = "2006-01-02T15:04:05Z07:00"
)

// DB is the app's database. It is safe for concurrent use.
type DB struct {
	conn *sql.DB
	// location turns instants into the local dates of search pieces.
	location *time.Location
}

// Open creates path's folder if needed, opens the SQLite database there and
// applies any pending migrations. location is the zone of the local dates
// kept in searchable pieces. Every error names path.
func Open(ctx context.Context, path string, location *time.Location) (*DB, error) {
	database, err := open(ctx, path, location)
	if err != nil {
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}
	return database, nil
}

func open(ctx context.Context, path string, location *time.Location) (*DB, error) {
	// The driver reads everything after '?' as connection settings.
	if strings.ContainsRune(path, '?') {
		return nil, errors.New("path must not contain '?'")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// Pragmas in the DSN apply to every pooled connection. _txlock=immediate
	// takes the write lock at BEGIN, so read-then-write transactions wait on
	// busy_timeout instead of failing when they upgrade.
	dsn := fmt.Sprintf(
		"%s?_txlock=immediate&_pragma=busy_timeout(%d)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)",
		path,
		busyTimeoutMS,
	)
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if err := migrate(ctx, conn); err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	return &DB{conn: conn, location: location}, nil
}

func migrate(ctx context.Context, conn *sql.DB) error {
	provider, err := newProvider(conn)
	if err != nil {
		return err
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

// newProvider builds the migration runner: the embedded SQL versions plus
// the Go ones.
func newProvider(conn *sql.DB) (*goose.Provider, error) {
	fsys, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return nil, err
	}
	provider, err := goose.NewProvider(
		goose.DialectSQLite3,
		conn,
		fsys,
		goose.WithGoMigrations(activityTypesMigration()),
	)
	if err != nil {
		return nil, fmt.Errorf("load migrations: %w", err)
	}
	return provider, nil
}

// ErrNotFound is returned when a row asked for by id does not exist.
var ErrNotFound = errors.New("not found")

// Close closes the database.
func (database *DB) Close() error {
	return database.conn.Close()
}

// SQL returns the connection pool, for queries that live in a feature
// package.
func (database *DB) SQL() *sql.DB {
	return database.conn
}

// Location returns the zone of the local dates kept in searchable pieces.
func (database *DB) Location() *time.Location {
	return database.location
}

// InTx runs work in a transaction, committing when work succeeds.
func (database *DB) InTx(ctx context.Context, work func(*sql.Tx) error) error {
	tx, err := database.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := work(tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

// CheckLimit rejects a row limit below one: SQLite reads a negative LIMIT as
// no limit at all, and zero rows is never what a caller wants.
func CheckLimit(limit int) error {
	if limit < 1 {
		return fmt.Errorf("limit %d must be positive", limit)
	}
	return nil
}

// FormatTime stores an instant; the zero time is stored as "".
func FormatTime(moment time.Time) string {
	if moment.IsZero() {
		return ""
	}
	return moment.UTC().Format(timeLayout)
}

// ParseTime reverses FormatTime.
func ParseTime(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	return time.Parse(timeLayout, value)
}

// CountBy runs a query returning (key, count) rows and collects them.
func CountBy(ctx context.Context, conn *sql.DB, query string) (map[string]int, error) {
	rows, err := conn.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close() // read-only; rows.Err reports any failure that matters
	counts := map[string]int{}
	for rows.Next() {
		var key string
		var count int
		if err := rows.Scan(&key, &count); err != nil {
			return nil, err
		}
		counts[key] = count
	}
	return counts, rows.Err()
}

// ScanAll reads every row of a query's result with scan. err is the query's
// error, so callers can pass QueryContext's results straight in.
func ScanAll[Row any](rows *sql.Rows, err error, scan func(*sql.Rows) (Row, error)) ([]Row, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close() // read-only; rows.Err reports any failure that matters
	var out []Row
	for rows.Next() {
		value, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, rows.Err()
}
