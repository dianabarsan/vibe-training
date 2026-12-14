package db

import "context"

// LastArchiveID is the id of the newest memory_archive row, for tests in
// package db_test.
func (database *DB) LastArchiveID(ctx context.Context) (int64, error) {
	var id int64
	err := database.conn.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM memory_archive`).Scan(&id)
	return id, err
}
