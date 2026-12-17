package activities

import (
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

// Feature serves the stored activities and their splits to the Data page.
// It has no background work, so it needs no Shutdown.
type Feature struct {
	database *db.DB
}

// Start returns the feature over env's database. The model and Garmin are not
// used: the sync fetches activities.
func Start(env llmtools.Env, _ llmconnector.Model, _ garminconnector.Garmin) *Feature {
	return &Feature{database: env.DB}
}
