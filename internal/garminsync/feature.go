package garminsync

import (
	"context"
	"log/slog"
	"sync"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

// Feature is the Garmin sync feature: the worker that keeps the database in
// step with Garmin, and the /api/data routes that show and steer it.
type Feature struct {
	worker   *Worker
	database *db.DB

	stopWorker context.CancelFunc
	workerDone sync.WaitGroup
}

// Start starts the sync worker and returns the feature. A nil garmin means no
// Garmin key is configured: the worker reports "not connected" and does
// nothing. The model is not used by this feature.
func Start(env llmtools.Env, _ llmconnector.Model, garmin garminconnector.Garmin) *Feature {
	worker := New(env.DB, garmin, env.Config.Location, slog.Default(), env.Now)

	ctx, stopWorker := context.WithCancel(context.Background())
	feature := &Feature{worker: worker, database: env.DB, stopWorker: stopWorker}
	feature.workerDone.Go(func() { worker.Run(ctx) })
	return feature
}

// Shutdown stops the worker, ending a running sync with its progress kept,
// and waits for it to return. Call it before the database closes.
func (feature *Feature) Shutdown() {
	feature.stopWorker()
	feature.workerDone.Wait()
}

// Status returns the worker's current state.
func (feature *Feature) Status(ctx context.Context) Status {
	return feature.worker.Status(ctx)
}
