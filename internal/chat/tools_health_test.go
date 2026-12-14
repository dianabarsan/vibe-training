package chat_test

import (
	"strings"
	"testing"
)

func TestGetSleepShallow(t *testing.T) {
	tools, database := newTools(t)
	addHealth(t, database, "sleep", "2026-12-03", sleepJSON("2026-12-03"))
	nights := items(t, runTool(t, tools, "get_sleep", `{"from": "2026-12-01", "to": "2026-12-07"}`), "nights")
	if len(nights) != 1 {
		t.Fatalf("got %d nights, want 1", len(nights))
	}
	wantKeys(
		t,
		nights[0],
		"date",
		"start",
		"end",
		"sleep",
		"nap",
		"score",
		"score_label",
		"avg_hr",
		"spo2_avg",
		"spo2_low",
		"resp_avg",
		"resp_low",
		"resp_high",
		"avg_stress",
		"feedback",
		"insight",
		"personal_insight",
	)
	wantValues(
		t,
		nights[0],
		map[string]any{
			"date":             "2026-12-03",
			"start":            "2026-12-02 23:30:00",
			"end":              "2026-12-03 07:15:00",
			"sleep":            "7:30:29",
			"nap":              "0:20:00",
			"score":            81,
			"score_label":      "GOOD",
			"avg_hr":           52,
			"spo2_avg":         94.6,
			"spo2_low":         88,
			"resp_avg":         14.2,
			"resp_low":         10,
			"resp_high":        19,
			"avg_stress":       18.5,
			"feedback":         "POSITIVE_DEEP",
			"insight":          "NONE",
			"personal_insight": "NOT_AVAILABLE",
		},
	)
}

func TestGetSleepFull(t *testing.T) {
	tools, database := newTools(t)
	addHealth(t, database, "sleep", "2026-12-03", sleepJSON("2026-12-03"))
	nights := items(
		t,
		runTool(t, tools, "get_sleep", `{"from": "2026-12-03", "to": "2026-12-03", "full": true}`),
		"nights",
	)
	night := nights[0]
	for _, gone := range []string{"id", "userProfilePK", "sleepQualityTypePK", "sleepMovement"} {
		if _, found := night[gone]; found {
			t.Errorf("full night keeps %s", gone)
		}
	}
	levels, ok := night["sleepLevels"].([]any)
	if !ok || len(levels) != 1 {
		t.Errorf("sleepLevels = %v, want the stage timeline", night["sleepLevels"])
	}
	wantValues(
		t,
		night,
		map[string]any{
			"date":             "2026-12-03",
			"sleepTimeSeconds": 27029,
			"deepSleepSeconds": 5400,
			"sleepNeed":        map[string]any{"baseline": 480, "feedback": "NO_CHANGE"},
			"sleepScores": map[string]any{
				"overall": map[string]any{"value": 81, "qualifierKey": "GOOD"},
				"stress":  map[string]any{"qualifierKey": "FAIR"},
			},
		},
	)
}

func TestGetDailyShallow(t *testing.T) {
	tools, database := newTools(t)
	addHealth(t, database, "daily", "2026-12-03", dailyJSON)
	days := items(t, runTool(t, tools, "get_daily", `{"from": "2026-12-03", "to": "2026-12-03"}`), "days")
	wantKeys(
		t,
		days[0],
		"date",
		"steps",
		"floors_up",
		"floors_down",
		"calories_total",
		"calories_active",
		"calories_resting",
		"hr_resting",
		"hr_min",
		"hr_max",
		"intensity_min_moderate",
		"intensity_min_vigorous",
		"resp_avg",
		"resp_min",
		"resp_max",
		"stress_avg",
		"stress_max",
		"stress_label",
		"stress_share",
		"body_battery_min",
		"body_battery_max",
		"body_battery_charged",
		"body_battery_drained",
		"body_battery_latest",
		"body_battery_feedback",
	)
	wantValues(
		t,
		days[0],
		map[string]any{
			"date":                   "2026-12-03",
			"steps":                  12345,
			"floors_up":              12,
			"floors_down":            10,
			"calories_total":         2200,
			"calories_active":        700,
			"calories_resting":       1500,
			"hr_resting":             50,
			"hr_min":                 45,
			"hr_max":                 175,
			"intensity_min_moderate": 20,
			"intensity_min_vigorous": 45,
			"resp_avg":               15,
			"resp_min":               9,
			"resp_max":               30,
			"stress_avg":             28,
			"stress_max":             90,
			"stress_label":           "calm",
			"stress_share":           map[string]any{"rest": 70, "low": 8, "medium": 2, "high": 1, "activity": 15},
			"body_battery_min":       20,
			"body_battery_max":       95,
			"body_battery_charged":   60,
			"body_battery_drained":   70,
			"body_battery_latest":    25,
			"body_battery_feedback":  "SLEEP_TIME_PASSED",
		},
	)
}

func TestGetDailyFull(t *testing.T) {
	tools, database := newTools(t)
	addHealth(t, database, "daily", "2026-12-03", dailyJSON)
	result := tools.Run(t.Context(), 0, "get_daily", `{"from": "2026-12-03", "to": "2026-12-03", "full": true}`)
	for _, gone := range []string{"uuid", "userProfilePk", "deviceId"} {
		if strings.Contains(result.Content, gone) {
			t.Errorf("full day keeps %s: %s", gone, result.Content)
		}
	}
	day := items(t, decode(t, result.Content), "days")[0]
	wantValues(
		t,
		day,
		map[string]any{
			"date":      "2026-12-03",
			"source":    "GARMIN",
			"heartRate": map[string]any{"minValue": 45, "maxValue": 175, "restingValue": 50},
		},
	)
	events := day["bodyBattery"].(map[string]any)["activityEvents"]
	wantValues(
		t,
		map[string]any{"events": events},
		map[string]any{"events": []any{
			map[string]any{"eventType": "SLEEP", "bodyBatteryImpact": 46},
		}},
	)
}

func TestGetHRV(t *testing.T) {
	tools, database := newTools(t)
	addHealth(t, database, "hrv", "2026-12-03", hrvJSON)
	for _, full := range []string{"false", "true"} {
		days := items(
			t,
			runTool(t, tools, "get_hrv", `{"from": "2026-12-03", "to": "2026-12-03", "full": `+full+`}`),
			"days",
		)
		wantKeys(
			t,
			days[0],
			"date",
			"last_night_avg",
			"weekly_avg",
			"last_night_5min_high",
			"baseline_low_upper",
			"baseline_balanced_low",
			"baseline_balanced_upper",
			"status",
			"feedback",
		)
		wantValues(
			t,
			days[0],
			map[string]any{
				"date":                    "2026-12-03",
				"last_night_avg":          51,
				"weekly_avg":              48,
				"last_night_5min_high":    70,
				"baseline_low_upper":      40,
				"baseline_balanced_low":   44,
				"baseline_balanced_upper": 55,
				"status":                  "BALANCED",
				"feedback":                "HRV_BALANCED_1",
			},
		)
	}
}

func TestGetVO2Max(t *testing.T) {
	tools, database := newTools(t)
	addHealth(t, database, "vo2max", "2026-12-03", vo2maxJSON)
	addHealth(t, database, "vo2max", "2026-12-04", vo2maxCyclingJSON)
	for _, full := range []string{"false", "true"} {
		days := items(
			t,
			runTool(
				t,
				tools,
				"get_vo2max",
				`{"from": "2026-12-03", "to": "2026-12-04", "full": `+full+`}`,
			),
			"days",
		)
		if len(days) != 2 {
			t.Fatalf("got %d days, want 2", len(days))
		}
		wantKeys(t, days[0], "date", "vo2max", "sport", "sub_sport")
		wantValues(
			t,
			days[0],
			map[string]any{
				"date":      "2026-12-03",
				"vo2max":    47.4,
				"sport":     "RUNNING",
				"sub_sport": "GENERIC",
			},
		)
		wantValues(t, days[1], map[string]any{"date": "2026-12-04", "vo2max": 47.6, "cycling_vo2max": 44.2})
	}
}
