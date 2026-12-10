package store

import "context"

// LastArchiveID is the id of the newest memory_archive row, for tests in
// package store_test.
func (store *Store) LastArchiveID(ctx context.Context) (int64, error) {
	var id int64
	err := store.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM memory_archive`).Scan(&id)
	return id, err
}
