package health

import (
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

// Feature serves the stored health data. It runs no background work, so it
// has no Shutdown.
type Feature struct {
	database *db.DB
}

// Start returns the health feature over env's database.
func Start(env llmtools.Env, _ llmconnector.Model, _ garminconnector.Garmin) *Feature {
	return &Feature{database: env.DB}
}
