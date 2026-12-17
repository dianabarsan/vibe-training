package garminsync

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

// dataTools reads the stored Garmin data for the model. location is the
// owner's zone, used for times Garmin stores as epoch milliseconds.
type dataTools struct {
	database *db.DB
	location *time.Location
}

// buildTools is garminsync's tool builder: the activity and health tools over
// env's database, in the order the model sees them.
func buildTools(env llmtools.Env, _ llmconnector.Model, _ garminconnector.Garmin) []llmtools.Tool {
	tools := &dataTools{database: env.DB, location: env.Config.Location}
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
				"temperature (°C), body battery change, run/walk parts; `full: true` adds per-km splits. " +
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
      "description": "runs: add per-km splits; default false"
    }
  },
  "required": [
    "id"
  ],
  "additionalProperties": false
}`,
			Run: tools.getActivity,
		},
		llmtools.ToolSpec{
			Name: "get_sleep",
			Description: "Returns nights; `date` is the day the night ends. " + llmtools.DateRule + " Each night: start and " +
				"end (local YYYY-MM-DD HH:MM:SS), sleep and nap (h:mm:ss), score (0-100), score_label, avg_hr (bpm), " +
				"spo2_avg and spo2_low (%), resp_avg, resp_low, resp_high (breaths/min), avg_stress (0-100), " +
				"feedback, insight, personal_insight. `full: true` returns Garmin's stored night instead (its own " +
				"key names, seconds and epoch milliseconds).",
			Parameters: rangeParameters,
			Run:        tools.getSleep,
		},
		llmtools.ToolSpec{
			Name: "get_daily",
			Description: "Returns daily summaries. " + llmtools.DateRule + " Each day: steps, floors_up, floors_down, " +
				"calories_total, calories_active, calories_resting (kcal), hr_resting, hr_min, hr_max (bpm), " +
				"intensity_min_moderate and intensity_min_vigorous (minutes), resp_avg, resp_min, resp_max " +
				"(breaths/min), stress_avg and stress_max (0-100), stress_label, stress_share (% of the day: rest, " +
				"low, medium, high, activity), body_battery_min, _max, _charged, _drained, _latest (0-100), " +
				"body_battery_feedback. `full: true` returns Garmin's stored day instead (its own key names).",
			Parameters: rangeParameters,
			Run:        tools.getDaily,
		},
		llmtools.ToolSpec{
			Name: "get_hrv",
			Description: "Returns overnight heart rate variability per day, in ms. " + llmtools.DateRule + " Each day: " +
				"last_night_avg, weekly_avg, last_night_5min_high, baseline_low_upper, baseline_balanced_low, " +
				"baseline_balanced_upper, status, feedback. `full` adds nothing.",
			Parameters: rangeParameters,
			Run:        tools.getHRV,
		},
		llmtools.ToolSpec{
			Name: "get_vo2max",
			Description: "Returns VO2max (ml/kg/min) on the days Garmin updated it. " + llmtools.DateRule + " Each day: " +
				"vo2max, sport, sub_sport, cycling_vo2max (when there is one). `full` adds nothing.",
			Parameters: rangeParameters,
			Run:        tools.getVO2Max,
		},
	)
}

// rangeParameters is the schema of the ranged health tools.
const rangeParameters = `{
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
    "full": {
      "type": "boolean",
      "description": "return Garmin's stored record instead of the picked fields; default false"
    }
  },
  "required": [
    "from",
    "to"
  ],
  "additionalProperties": false
}`
