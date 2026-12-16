package garminsync_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

func TestToolMissingFieldsOmitted(t *testing.T) {
	tools, database := newTools(t)
	addActivity(
		t,
		database,
		garminsync.Activity{
			ID:         401,
			StartLocal: at("2015-03-01", "10:00:00"),
			TypeKey:    "running",
			TypeID:     1,
			Name:       "Old run",
		},
		bareRunJSON,
	)
	addHealth(t, database, "sleep", "2015-03-01", emptySleepJSON)
	activityKeys := []string{"id", "start", "type", "name"}
	for _, call := range []struct {
		name, arguments, list string
		keys                  []string
	}{
		{"list_activities", `{"from": "2015-03-01", "to": "2015-03-01"}`, "activities", activityKeys},
		{"get_activity", `{"id": 401, "full": true}`, "", activityKeys},
		{"get_sleep", `{"from": "2015-03-01", "to": "2015-03-01"}`, "nights", []string{"date"}},
		{
			"get_sleep",
			`{"from": "2015-03-01", "to": "2015-03-01", "full": true}`,
			"nights",
			[]string{"date", "deviceRemCapable"},
		},
	} {
		result := tools.Run(t, call.name, call.arguments)
		if strings.Contains(result.Content, "null") || result.ErrCode != "" {
			t.Errorf("%s(%s) = %s %s", call.name, call.arguments, result.ErrCode, result.Content)
		}
		body := decode(t, result.Content)
		if call.list == "" {
			wantKeys(t, activityOf(t, body), call.keys...)
		} else {
			wantKeys(t, items(t, body, call.list)[0], call.keys...)
		}
	}
}

func TestToolBadRange(t *testing.T) {
	tools, _ := newTools(t)
	for name, arguments := range map[string]string{
		"from after to":       `{"from": "2026-12-05", "to": "2026-12-04"}`,
		"367 days":            `{"from": "2024-01-01", "to": "2025-01-01"}`,
		"not a calendar date": `{"from": "2026-13-01", "to": "2026-12-04"}`,
		"not a date":          `{"from": "2026-12-01", "to": "yesterday"}`,
	} {
		t.Run(name, func(t *testing.T) {
			for _, tool := range []string{"list_activities", "get_sleep", "get_daily", "get_hrv", "get_vo2max"} {
				runFailing(t, tools, tool, arguments, "bad_range")
			}
		})
	}
	runTool(t, tools, "get_sleep", `{"from": "2024-01-01", "to": "2024-12-31"}`)
}

func TestToolUnknownID(t *testing.T) {
	tools, _ := newTools(t)
	runFailing(t, tools, "get_activity", `{"id": 999}`, "not_found")
}

func TestToolBadArguments(t *testing.T) {
	tools, _ := newTools(t)
	for _, call := range []struct{ name, arguments string }{
		{"list_activities", `{"from": "2026-12-01"`},
		{"list_activities", `{"from": "2026-12-01"}`},
		{"get_sleep", ``},
		{
			"get_daily",
			`{
  "from": "2026-12-01",
  "to": "2026-12-02",
  "days": 3
}`,
		},
		{"get_activity", `{"id": "101"}`},
		{"get_activity", `{}`},
		{"get_hrv", `[]`},
		{"get_vo2max", `{"from": "2026-12-01", "to": "2026-12-02"} {}`},
	} {
		runFailing(t, tools, call.name, call.arguments, "bad_arguments")
	}
}

func TestInitRegistersGarminTools(t *testing.T) {
	env := llmtools.Env{DB: openStore(t), Config: config.Config{Location: time.UTC}, Now: time.Now}
	var names []string
	for _, tool := range llmtools.Build(env, nil, nil) {
		names = append(names, tool.Spec.Name)
	}
	want := []string{"list_activities", "get_activity", "get_sleep", "get_daily", "get_hrv", "get_vo2max"}
	if !slices.Equal(names, want) {
		t.Errorf("registered tools = %v, want %v", names, want)
	}
}

func TestToolListActivitiesDefinition(t *testing.T) {
	tools, _ := newTools(t)
	wantDefinition(t, tools["list_activities"].Spec,
		"Lists activities, oldest first. "+
			llmtools.DateRule+
			" Optional `type` is a Garmin type key; a parent key also matches its child types (running includes trail_running and treadmill_running). "+
			"Each item: id, start (local YYYY-MM-DD HH:MM:SS), type, name, distance_km, duration (h:mm:ss), "+
			"avg_hr (bpm), pace_min_km (m:ss per km, runs only), training_load, aerobic_te, place. "+
			"Missing values are left out.",
		`{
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
}`)
}

func TestToolGetActivityDefinition(t *testing.T) {
	tools, _ := newTools(t)
	wantDefinition(t, tools["get_activity"].Spec,
		"Returns one activity by id (from list_activities). "+
			"Runs: start/end (local), distance_km, durations (h:mm:ss), "+
			"pace and grade-adjusted pace (m:ss per km), heart rate (bpm) and time in HR zones, training effect, "+
			"cadence, stride, power (W), fastest 1k/mile/5k, elevation (m), temperature (°C), "+
			"body battery change, run/walk parts; `full: true` adds per-km splits. "+
			"Strength: exercises with sets, reps, max_weight_kg, volume_kg. "+
			"Other types: Garmin's fields in snake_case, distance in km, durations h:mm:ss, speeds as pace (m:ss per km) (vertical speed stays in m/s). "+
			"Missing values are left out.",
		`{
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
}`)
}

func TestToolGetSleepDefinition(t *testing.T) {
	tools, _ := newTools(t)
	wantDefinition(t, tools["get_sleep"].Spec,
		"Returns nights; `date` is the day the night ends. "+
			llmtools.DateRule+
			" Each night: start and end (local YYYY-MM-DD HH:MM:SS), sleep and nap (h:mm:ss), score (0-100), "+
			"score_label, avg_hr (bpm), spo2_avg and spo2_low (%), resp_avg, resp_low, resp_high (breaths/min), "+
			"avg_stress (0-100), feedback, insight, personal_insight. "+
			"`full: true` returns Garmin's stored night instead (its own key names, seconds and epoch milliseconds).",
		`{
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
}`)
}

func TestToolGetDailyDefinition(t *testing.T) {
	tools, _ := newTools(t)
	wantDefinition(t, tools["get_daily"].Spec,
		"Returns daily summaries. "+
			llmtools.DateRule+
			" Each day: steps, floors_up, floors_down, calories_total, calories_active, calories_resting (kcal), "+
			"hr_resting, hr_min, hr_max (bpm), intensity_min_moderate and intensity_min_vigorous (minutes), "+
			"resp_avg, resp_min, resp_max (breaths/min), stress_avg and stress_max (0-100), stress_label, "+
			"stress_share (% of the day: rest, low, medium, high, activity), body_battery_min, _max, _charged, "+
			"_drained, _latest (0-100), body_battery_feedback. "+
			"`full: true` returns Garmin's stored day instead (its own key names).",
		`{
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
}`)
}

func TestToolGetHrvDefinition(t *testing.T) {
	tools, _ := newTools(t)
	wantDefinition(t, tools["get_hrv"].Spec,
		"Returns overnight heart rate variability per day, in ms. "+
			llmtools.DateRule+
			" Each day: last_night_avg, weekly_avg, last_night_5min_high, baseline_low_upper, "+
			"baseline_balanced_low, baseline_balanced_upper, status, feedback. "+
			"`full` adds nothing.",
		`{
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
}`)
}

func TestToolGetVo2maxDefinition(t *testing.T) {
	tools, _ := newTools(t)
	wantDefinition(t, tools["get_vo2max"].Spec,
		"Returns VO2max (ml/kg/min) on the days Garmin updated it. "+
			llmtools.DateRule+
			" Each day: vo2max, sport, sub_sport, cycling_vo2max (when there is one). "+
			"`full` adds nothing.",
		`{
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
}`)
}
