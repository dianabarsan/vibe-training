package activities_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

func TestInitRegistersActivityTools(t *testing.T) {
	env := llmtools.Env{DB: openStore(t), Config: config.Config{Location: time.UTC}, Now: time.Now}
	var names []string
	for _, tool := range llmtools.Build(env, nil, nil) {
		names = append(names, tool.Spec.Name)
	}
	if want := []string{"list_activities", "get_activity"}; !slices.Equal(names, want) {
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
			"body battery change, run/walk parts; `full: true` adds splits (the watch's laps, a lap over 1 km cut into kilometres). "+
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
      "description": "runs: add splits; default false"
    }
  },
  "required": [
    "id"
  ],
  "additionalProperties": false
}`)
}

func TestToolMissingFieldsOmitted(t *testing.T) {
	tools, database := newTools(t)
	addActivity(
		t,
		database,
		activities.Activity{
			ID:         401,
			StartLocal: at("2015-03-01", "10:00:00"),
			TypeKey:    "running",
			TypeID:     1,
			Name:       "Old run",
		},
		bareRunJSON,
	)
	keys := []string{"id", "start", "type", "name"}
	list := tools.Run(t, "list_activities", `{"from": "2015-03-01", "to": "2015-03-01"}`)
	full := tools.Run(t, "get_activity", `{"id": 401, "full": true}`)
	for _, result := range []toolResult{list, full} {
		if strings.Contains(result.Content, "null") || result.ErrCode != "" {
			t.Errorf("result = %s %s, want no nulls", result.ErrCode, result.Content)
		}
	}
	wantKeys(t, listed(t, decode(t, list.Content))[0], keys...)
	wantKeys(t, activityOf(t, decode(t, full.Content)), keys...)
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
			runFailing(t, tools, "list_activities", arguments, "bad_range")
		})
	}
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
		{"get_activity", `{"id": "101"}`},
		{"get_activity", `{}`},
	} {
		runFailing(t, tools, call.name, call.arguments, "bad_arguments")
	}
}
