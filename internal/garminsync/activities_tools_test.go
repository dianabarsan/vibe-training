package garminsync_test

import (
	"database/sql"
	"fmt"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
)

// runFields is the run rule's shallow field list.
var runFields = []string{
	"id",
	"start",
	"end",
	"type",
	"name",
	"place",
	"distance_km",
	"duration",
	"moving_time",
	"elapsed_time",
	"pace_min_km",
	"gap_min_km",
	"max_speed_min_km",
	"avg_hr",
	"max_hr",
	"hr_zone_1",
	"hr_zone_2",
	"hr_zone_3",
	"hr_zone_4",
	"hr_zone_5",
	"aerobic_te",
	"anaerobic_te",
	"te_label",
	"training_load",
	"aerobic_te_message",
	"anaerobic_te_message",
	"cadence_avg",
	"cadence_max",
	"stride_m",
	"ground_contact_ms",
	"vertical_oscillation_cm",
	"vertical_ratio",
	"power_avg",
	"power_max",
	"power_norm",
	"power_zone_1",
	"power_zone_2",
	"power_zone_3",
	"power_zone_4",
	"power_zone_5",
	"fastest_1k",
	"fastest_mile",
	"fastest_5k",
	"elev_gain_m",
	"elev_loss_m",
	"elev_min_m",
	"elev_max_m",
	"calories",
	"body_battery_change",
	"resp_avg",
	"resp_min",
	"resp_max",
	"intensity_min_moderate",
	"intensity_min_vigorous",
	"temp_min_c",
	"temp_max_c",
	"lap_count",
	"run_walk",
}

// storeAll stores a run (101), a trail run under it (102), a strength session
// (201) and a mobility session (301).
func storeAll(t *testing.T, database *db.DB) {
	t.Helper()
	addActivity(
		t,
		database,
		garminsync.Activity{
			ID:           101,
			StartLocal:   at("2026-12-03", "09:00:00"),
			TypeKey:      "running",
			TypeID:       1,
			ParentTypeID: 17,
			Name:         "Morning Run",
		},
		runJSON(101, "running"),
	)
	addActivity(
		t,
		database,
		garminsync.Activity{
			ID:           102,
			StartLocal:   at("2026-12-03", "18:00:00"),
			TypeKey:      "trail_running",
			TypeID:       6,
			ParentTypeID: 1,
			Name:         "Morning Run",
		},
		runJSON(102, "trail_running"),
	)
	addActivity(
		t,
		database,
		garminsync.Activity{
			ID:           201,
			StartLocal:   at("2026-12-04", "18:00:00"),
			TypeKey:      "strength_training",
			TypeID:       13,
			ParentTypeID: 29,
			Name:         "Legs",
		},
		strengthJSON,
	)
	addActivity(
		t,
		database,
		garminsync.Activity{
			ID:           301,
			StartLocal:   at("2026-12-05", "07:30:00"),
			TypeKey:      "mobility",
			TypeID:       266,
			ParentTypeID: 29,
			Name:         "Stretch",
		},
		mobilityJSON,
	)
}

func TestListActivitiesFields(t *testing.T) {
	tools, database := newTools(t)
	storeAll(t, database)
	body := runTool(t, tools, "list_activities", `{"from": "2026-12-01", "to": "2026-12-31"}`)
	activities := items(t, body, "activities")
	if len(activities) != 4 {
		t.Fatalf("got %d activities, want 4", len(activities))
	}
	run, strength := activities[0], activities[2]
	wantKeys(
		t,
		run,
		"id",
		"start",
		"type",
		"name",
		"distance_km",
		"duration",
		"avg_hr",
		"pace_min_km",
		"training_load",
		"aerobic_te",
		"place",
	)
	wantValues(
		t,
		run,
		map[string]any{
			"id":            101,
			"start":         "2026-12-03 09:00:00",
			"type":          "running",
			"name":          "Morning Run",
			"distance_km":   10.12,
			"duration":      "0:50:06",
			"avg_hr":        151.6,
			"pace_min_km":   "5:45",
			"training_load": 87.53,
			"aerobic_te":    3.3,
			"place":         "Riverside",
		},
	)
	wantKeys(t, strength, "id", "start", "type", "name", "duration", "avg_hr", "training_load", "aerobic_te")
	wantNoPrivateData(t, tools.Run(t, "list_activities", `{"from": "2026-12-01", "to": "2026-12-31"}`).Content)
}

func TestListActivitiesTypeFilter(t *testing.T) {
	tools, database := newTools(t)
	storeAll(t, database)
	for typeKey, wantIDs := range map[string][]float64{
		"running":       {101, 102},
		"trail_running": {102},
		"yoga":          {},
	} {
		body := runTool(
			t,
			tools,
			"list_activities",
			fmt.Sprintf(
				`{
  "from": "2026-12-01",
  "to": "2026-12-31",
  "type": %q
}`,
				typeKey,
			),
		)
		var gotIDs []float64
		for _, activity := range items(t, body, "activities") {
			gotIDs = append(gotIDs, activity["id"].(float64))
		}
		if fmt.Sprint(gotIDs) != fmt.Sprint(wantIDs) {
			t.Errorf("type %s: ids %v, want %v", typeKey, gotIDs, wantIDs)
		}
	}
}

func TestGetActivityRunShallow(t *testing.T) {
	tools, database := newTools(t)
	storeAll(t, database)
	for _, id := range []string{"101", "102"} {
		activity := activityOf(t, runTool(t, tools, "get_activity", `{"id": `+id+`}`))
		wantKeys(t, activity, runFields...)
		wantValues(
			t,
			activity,
			map[string]any{
				"end":                     "2026-12-03 09:51:40",
				"moving_time":             "0:49:50",
				"elapsed_time":            "0:51:40",
				"gap_min_km":              "5:33",
				"max_speed_min_km":        "4:10",
				"max_hr":                  172,
				"hr_zone_1":               "0:01:00",
				"hr_zone_5":               "0:00:45",
				"anaerobic_te":            0.5,
				"te_label":                "AEROBIC_BASE",
				"aerobic_te_message":      "IMPROVING_AEROBIC_BASE_8",
				"cadence_avg":             168.4,
				"cadence_max":             180,
				"stride_m":                0.9,
				"ground_contact_ms":       251.7,
				"vertical_oscillation_cm": 8.01,
				"vertical_ratio":          8.87,
				"power_norm":              260,
				"power_zone_5":            "0:00:50",
				"fastest_1k":              "0:05:00",
				"fastest_mile":            "0:08:20",
				"fastest_5k":              "0:26:40",
				"elev_gain_m":             45,
				"elev_min_m":              80.2,
				"body_battery_change":     -12,
				"resp_max":                45.3,
				"intensity_min_vigorous":  40,
				"temp_min_c":              2,
				"temp_max_c":              9,
				"lap_count":               10,
				"run_walk": map[string]any{
					"run":  map[string]any{"count": 3, "distance_km": 9.5, "duration": "0:45:00", "pace_min_km": "4:46"},
					"walk": map[string]any{"count": 2, "distance_km": 0.6, "duration": "0:05:00", "pace_min_km": "8:20"},
				},
			},
		)
	}
	run := activityOf(t, runTool(t, tools, "get_activity", `{"id": 101}`))
	wantValues(t, run, map[string]any{"id": 101, "start": "2026-12-03 09:00:00", "type": "running"})
}

func TestGetActivityRunFull(t *testing.T) {
	tools, database := newTools(t)
	storeAll(t, database)
	splits := []garminsync.Split{
		{Index: 1, DistanceM: 1000, DurationS: 330.4, AvgHR: 150, ElevGainM: sql.Null[float64]{V: 4.25, Valid: true}},
		{Index: 2, DistanceM: 450, DurationS: 140, AvgHR: 160, Partial: true},
	}
	if err := garminsync.ReplaceSplits(t.Context(), database, 101, splits); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	activity := activityOf(t, runTool(t, tools, "get_activity", `{"id": 101, "full": true}`))
	wantKeys(t, activity, append([]string{"splits"}, runFields...)...)
	wantValues(
		t,
		activity,
		map[string]any{"splits": []any{
			map[string]any{"km": 1, "duration": "0:05:30", "pace_min_km": "5:30", "avg_hr": 150, "elev_gain_m": 4.25},
			map[string]any{
				"km":          2,
				"duration":    "0:02:20",
				"pace_min_km": "5:11",
				"avg_hr":      160,
				"distance_km": 0.45,
				"partial":     true,
			},
		}},
	)
}

func TestGetActivityStrength(t *testing.T) {
	tools, database := newTools(t)
	storeAll(t, database)
	for _, arguments := range []string{`{"id": 201}`, `{"id": 201, "full": true}`} {
		activity := activityOf(t, runTool(t, tools, "get_activity", arguments))
		wantKeys(
			t,
			activity,
			"id",
			"start",
			"end",
			"type",
			"name",
			"duration",
			"avg_hr",
			"max_hr",
			"hr_zone_1",
			"hr_zone_2",
			"hr_zone_3",
			"hr_zone_4",
			"hr_zone_5",
			"exercises",
			"total_sets",
			"total_reps",
			"aerobic_te",
			"anaerobic_te",
			"te_label",
			"training_load",
			"aerobic_te_message",
			"anaerobic_te_message",
			"calories",
			"body_battery_change",
		)
		wantValues(
			t,
			activity,
			map[string]any{
				"end":        "2026-12-04 18:45:00",
				"hr_zone_5":  "0:00:00",
				"total_sets": 8,
				"total_reps": 77,
				"exercises": []any{
					map[string]any{
						"category":      "CALF_RAISE",
						"sets":          2,
						"reps":          58,
						"max_weight_kg": 20,
						"volume_kg":     520,
						"duration":      "0:03:41",
					},
					map[string]any{
						"category":      "CALF_RAISE",
						"sub_category":  "SINGLE_LEG_STANDING_DUMBBELL_CALF_RAISE",
						"sets":          6,
						"reps":          19,
						"max_weight_kg": 0,
						"volume_kg":     0,
						"duration":      "0:01:01",
					},
				},
			},
		)
	}
}

func TestGetActivityDefaultRule(t *testing.T) {
	tools, database := newTools(t)
	storeAll(t, database)
	activity := activityOf(t, runTool(t, tools, "get_activity", `{"id": 301}`))
	wantKeys(
		t,
		activity,
		"id",
		"name",
		"start",
		"end",
		"type",
		"pool_length_m",
		"distance_km",
		"duration",
		"moving_duration",
		"average_speed_min_km",
		"max_vertical_speed",
		"average_hr",
		"max_hr",
		"hr_time_in_zone_1",
		"fastest_split_1000",
		"calories",
		"location_name",
		"active_lengths",
		"lap_count",
		"exercises",
		"nested",
	)
	wantValues(
		t,
		activity,
		map[string]any{
			"id":                   301,
			"name":                 "Stretch",
			"start":                "2026-12-05 07:30:00",
			"end":                  "2026-12-05 07:55:00",
			"type":                 "mobility",
			"pool_length_m":        25,
			"distance_km":          1.5,
			"duration":             "0:25:00",
			"moving_duration":      "0:23:20",
			"average_speed_min_km": "16:40",
			"max_vertical_speed":   0.4,
			"hr_time_in_zone_1":    "0:02:05",
			"fastest_split_1000":   "0:06:40",
			"active_lengths":       0,
			"exercises": []any{map[string]any{
				"category":      "UNKNOWN",
				"sets":          1,
				"reps":          7,
				"max_weight_kg": 0,
				"volume_kg":     0,
				"duration":      "0:25:51",
			}},
			"nested": map[string]any{"pool_length_m": 25},
		},
	)
	full := activityOf(t, runTool(t, tools, "get_activity", `{"id": 301, "full": true}`))
	wantValues(t, full, activity)
}

func TestGetActivityNeverSendsName(t *testing.T) {
	tools, database := newTools(t)
	storeAll(t, database)
	for _, id := range []string{"101", "102", "201", "301"} {
		for _, full := range []string{"false", "true"} {
			result := tools.Run(t, "get_activity", `{"id": `+id+`, "full": `+full+`}`)
			if result.ErrCode != "" {
				t.Fatalf("get_activity %s: %s", id, result.ErrMessage)
			}
			wantNoPrivateData(t, result.Content)
		}
	}
}

func TestActivityStartIsGarmins(t *testing.T) {
	tools, database := newTools(t)
	addActivity(
		t,
		database,
		garminsync.Activity{ID: 601, StartLocal: at("2026-12-06", "08:00:00"), TypeKey: "yoga", TypeID: 43},
		`{
  "activityId": 601,
  "startTimeLocal": "2026-12-06 08:00:07.0"
}`,
	)
	activity := activityOf(t, runTool(t, tools, "get_activity", `{"id": 601}`))
	listed := items(t, runTool(t, tools, "list_activities", `{"from": "2026-12-06", "to": "2026-12-06"}`), "activities")
	for _, got := range []any{activity["start"], listed[0]["start"]} {
		if got != "2026-12-06 08:00:07.0" {
			t.Errorf("start = %v, want Garmin's startTimeLocal unchanged", got)
		}
	}
}
