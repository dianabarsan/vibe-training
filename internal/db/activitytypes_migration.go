package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/pressly/goose/v3"
)

// activityTypesVersion is 00007_activity_types: a Go migration, because
// standard SQL can't read the raw JSON.
const activityTypesVersion = 7

func activityTypesMigration() *goose.Migration {
	return goose.NewGoMigration(
		activityTypesVersion,
		&goose.GoFunc{RunTx: fillActivityTypes},
		// 00006 drops the columns, so there is nothing to undo here.
		&goose.GoFunc{RunTx: func(context.Context, *sql.Tx) error { return nil }},
	)
}

type activityTypeIDs struct {
	ActivityType struct {
		TypeID       int64 `json:"typeId"`
		ParentTypeID int64 `json:"parentTypeId"`
	} `json:"activityType"`
}

type rawActivity struct {
	ID  int64
	Raw string
}

// fillActivityTypes sets type_id and parent_type_id from every activity's raw
// JSON, then parent_type_key from the stored activity of the parent type.
func fillActivityTypes(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, raw FROM activities`)
	activities, err := ScanAll(rows, err, func(rows *sql.Rows) (activity rawActivity, err error) {
		err = rows.Scan(&activity.ID, &activity.Raw)
		return activity, err
	})
	if err != nil {
		return fmt.Errorf("read activities: %w", err)
	}
	for _, activity := range activities {
		var ids activityTypeIDs
		if err := json.Unmarshal([]byte(activity.Raw), &ids); err != nil {
			return fmt.Errorf("activity %d raw: %w", activity.ID, err)
		}
		_, err := tx.ExecContext(
			ctx,
			`UPDATE activities SET type_id = ?, parent_type_id = ? WHERE id = ?`,
			ids.ActivityType.TypeID,
			ids.ActivityType.ParentTypeID,
			activity.ID,
		)
		if err != nil {
			return fmt.Errorf("activity %d types: %w", activity.ID, err)
		}
	}
	_, err = tx.ExecContext(
		ctx,
		`
		UPDATE activities SET parent_type_key = COALESCE(
			(SELECT parent.type_key FROM activities AS parent WHERE parent.type_id = activities.parent_type_id LIMIT 1), '')
		WHERE parent_type_id <> 0`,
	)
	return err
}
