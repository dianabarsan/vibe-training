package memories

import (
	"context"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

// Waker is told after an entry is edited or deleted, so the archived entry's
// piece gets embedded.
type Waker interface {
	Wake()
}

// Feature is the memory feature: the about-me block with its split worker,
// the entries, and the /api/memory routes.
type Feature struct {
	splitter *Splitter
	database *db.DB
	waker    Waker
	location *time.Location
	now      func() time.Time
}

// Start starts the split worker and returns the feature. A nil model means
// the LLM is not connected: saved versions stay pending. waker must not be
// nil. garmin is not used by this feature.
func Start(env llmtools.Env, model llmconnector.Model, _ garminconnector.Garmin, waker Waker) *Feature {
	var splitModel Model
	if model != nil {
		splitModel = model
	}
	splitter := NewSplitter(env.DB, splitModel, env.Config.Location, env.Now)
	splitter.Start()
	return &Feature{splitter: splitter, database: env.DB, waker: waker, location: env.Config.Location, now: env.Now}
}

// Shutdown cancels a running split and waits for the worker to end.
func (feature *Feature) Shutdown() {
	feature.splitter.Shutdown()
}

// editMemory changes a chat entry, archiving the old one, and wakes the waker.
func (feature *Feature) editMemory(ctx context.Context, id int64, edit MemoryEdit) error {
	return feature.wakeAfter(EditMemory(ctx, feature.database, id, edit, feature.now()))
}

// deleteMemory archives and deletes a chat entry, and wakes the waker.
func (feature *Feature) deleteMemory(ctx context.Context, id int64) error {
	return feature.wakeAfter(DeleteMemory(ctx, feature.database, id, feature.now()))
}

// wakeAfter wakes the waker unless err is set, and returns err.
func (feature *Feature) wakeAfter(err error) error {
	if err == nil {
		feature.waker.Wake()
	}
	return err
}
