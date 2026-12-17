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
	addHealth(t, database, "sleep", "2015-03-01", emptySleepJSON)
	for _, call := range []struct {
		name, arguments, list string
		keys                  []string
	}{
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
		wantKeys(t, items(t, decode(t, result.Content), call.list)[0], call.keys...)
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
			for _, tool := range []string{"get_sleep", "get_daily", "get_hrv", "get_vo2max"} {
				runFailing(t, tools, tool, arguments, "bad_range")
			}
		})
	}
	runTool(t, tools, "get_sleep", `{"from": "2024-01-01", "to": "2024-12-31"}`)
}

func TestToolBadArguments(t *testing.T) {
	tools, _ := newTools(t)
	for _, call := range []struct{ name, arguments string }{
		{"get_sleep", ``},
		{
			"get_daily",
			`{
  "from": "2026-12-01",
  "to": "2026-12-02",
  "days": 3
}`,
		},
		{"get_hrv", `[]`},
		{"get_vo2max", `{"from": "2026-12-01", "to": "2026-12-02"} {}`},
	} {
		runFailing(t, tools, call.name, call.arguments, "bad_arguments")
	}
}

func TestInitRegistersGarminTools(t *testing.T) {
	env := llmtools.Env{DB: openStore(t), Config: config.Config{Location: time.UTC}, Now: time.Now}
	// The test binary also links activities, whose tools register too.
	var names []string
	for _, tool := range llmtools.Build(env, nil, nil) {
		if !slices.Contains([]string{"list_activities", "get_activity"}, tool.Spec.Name) {
			names = append(names, tool.Spec.Name)
		}
	}
	want := []string{"get_sleep", "get_daily", "get_hrv", "get_vo2max"}
	if !slices.Equal(names, want) {
		t.Errorf("registered tools = %v, want %v", names, want)
	}
	own := garminsync.BuildTools(env, nil, nil)
	if len(own) != len(want) {
		t.Errorf("garminsync builds %d tools, want only the %d health tools", len(own), len(want))
	}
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
