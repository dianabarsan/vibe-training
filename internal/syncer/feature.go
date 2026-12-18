package syncer

import (
	"context"
	"log/slog"
	"sync"

	"github.com/dianabarsan/vibe-training/internal/garminconnector"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

// Feature is the Garmin sync: its worker and its routes.
type Feature struct {
	worker     *Worker
	stopWorker context.CancelFunc
	workerDone sync.WaitGroup
}

// Start creates the worker and runs it in one goroutine. A nil garmin means
// no key: the worker stays not_connected.
func Start(env llmtools.Env, _ llmconnector.Model, garmin garminconnector.Garmin) *Feature {
	worker := newWorker(env.DB, garmin, env.Config.Location, slog.Default(), env.Now)
	ctx, stopWorker := context.WithCancel(context.Background())
	feature := &Feature{worker: worker, stopWorker: stopWorker}
	feature.workerDone.Go(func() { worker.run(ctx) })
	return feature
}

// Shutdown stops the worker and waits for it to return; call it before the
// database closes.
func (feature *Feature) Shutdown() {
	feature.stopWorker()
	feature.workerDone.Wait()
}

// Status returns the worker's state and its last sync.
func (feature *Feature) Status(ctx context.Context) Status {
	return feature.worker.Status(ctx)
}
