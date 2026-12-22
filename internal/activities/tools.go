package activities

import (
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

func init() {
	llmtools.Register(buildTools)
}

// activityTools reads the stored activities for the model. location is the
// owner's zone, used for times Garmin stores as epoch milliseconds.
type activityTools struct {
	database *db.DB
	location *time.Location
}

// buildTools is the activities tool builder: list_activities and
// get_activity over env's database, in the order the model sees them.
func buildTools(env llmtools.Env, _ llmconnector.Model, _ garminconnector.Garmin) []llmtools.Tool {
	tools := &activityTools{database: env.DB, location: env.Config.Location}
	return llmtools.FromSpecs(
		llmtools.ToolSpec{
			Name: "list_activities",
			Description: "Lists activities, oldest first. " + llmtools.DateRule + " Optional `type` is a Garmin type key; " +
				"a parent key also matches its child types (running includes trail_running and treadmill_running). " +
				"Each item: id, start (local YYYY-MM-DD HH:MM:SS), type, name, distance_km, duration (h:mm:ss), " +
				"avg_hr (bpm), pace_min_km (m:ss per km, runs only), training_load, aerobic_te, place. " +
				"Missing values are left out.",
			Parameters: `{
  "type": "object",
  "properties": {
    "from": {
      "type": "string",
      "description": "first local date, YYYY-MM-DD"
    },
    "to": {
      "type": "string",
      "description": "last local date, YYYY-MM-DD, inclusive"
    },
    "type": {
      "type": "string",
      "description": "Garmin activity type key; empty for all"
    }
  },
  "required": [
    "from",
    "to"
  ],
  "additionalProperties": false
}`,
			Run: tools.listActivities,
		},
		llmtools.ToolSpec{
			Name: "get_activity",
			Description: "Returns one activity by id (from list_activities). Runs: start/end (local), distance_km, " +
				"durations (h:mm:ss), pace and grade-adjusted pace (m:ss per km), heart rate (bpm) and time in " +
				"HR zones, training effect, cadence, stride, power (W), fastest 1k/mile/5k, elevation (m), " +
				"temperature (°C), body battery change, run/walk parts; `full: true` adds splits (the watch's laps, a lap over 1 km cut into kilometres). " +
				"Strength: exercises with sets, reps, max_weight_kg, volume_kg. Other types: Garmin's fields in " +
				"snake_case, distance in km, durations h:mm:ss, speeds as pace (m:ss per km) (vertical speed stays in m/s). " +
				"Missing values are left out.",
			Parameters: `{
  "type": "object",
  "properties": {
    "id": {
      "type": "integer",
      "description": "activity id"
    },
    "full": {
      "type": "boolean",
      "description": "runs: add splits; default false"
    }
  },
  "required": [
    "id"
  ],
  "additionalProperties": false
}`,
			Run: tools.getActivity,
		},
	)
}
