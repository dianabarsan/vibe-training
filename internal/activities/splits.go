package activities

import (
	"context"
	"fmt"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// GetSplits returns the activity's splits in order.
func GetSplits(ctx context.Context, database *db.DB, activityID int64) ([]Split, error) {
	splits, err := getSplits(ctx, database, activityID)
	if err != nil {
		return nil, fmt.Errorf("splits of activity %d: %w", activityID, err)
	}
	return splits, nil
}
