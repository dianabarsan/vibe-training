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

// buildTools is garminsync's tool builder: the health tools over
// env's database, in the order the model sees them.
func buildTools(env llmtools.Env, _ llmconnector.Model, _ garminconnector.Garmin) []llmtools.Tool {
	tools := &dataTools{database: env.DB, location: env.Config.Location}
	return llmtools.FromSpecs(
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
