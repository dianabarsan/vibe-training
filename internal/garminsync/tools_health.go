package garminsync

import (
	"context"
	"maps"
	"strings"
	"time"

	"github.com/dianabarsan/vibe-training/internal/formatters"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

// Health kinds as the store keeps them.
const (
	kindSleep  = "sleep"
	kindDaily  = "daily"
	kindHRV    = "hrv"
	kindVO2Max = "vo2max"
)

// dailyFields are get_daily's fields besides date and stress_share.
var dailyFields = []field{
	{"steps", "movement.steps.value", asNumber},
	{"floors_up", "movement.floorsAscended.value", asNumber},
	{"floors_down", "movement.floorsDescended.value", asNumber},
	{"calories_total", "calories.burnedTotal", asNumber},
	{"calories_active", "calories.burnedActive", asNumber},
	{"calories_resting", "calories.burnedResting", asNumber},
	{"hr_resting", "heartRate.restingValue", asNumber},
	{"hr_min", "heartRate.minValue", asNumber},
	{"hr_max", "heartRate.maxValue", asNumber},
	{"intensity_min_moderate", "intensityMinutes.moderate", asNumber},
	{"intensity_min_vigorous", "intensityMinutes.vigorous", asNumber},
	{"resp_avg", "respiration.avgValue", asNumber},
	{"resp_min", "respiration.minValue", asNumber},
	{"resp_max", "respiration.maxValue", asNumber},
	{"stress_avg", "stress.avgLevel", asNumber},
	{"stress_max", "stress.maxLevel", asNumber},
	{"stress_label", "stress.qualifier", asTextValue},
	{"body_battery_min", "bodyBattery.minValue", asNumber},
	{"body_battery_max", "bodyBattery.maxValue", asNumber},
	{"body_battery_charged", "bodyBattery.chargedValue", asNumber},
	{"body_battery_drained", "bodyBattery.drainedValue", asNumber},
	{"body_battery_latest", "bodyBattery.latestValue", asNumber},
	{"body_battery_feedback", "bodyBattery.endOfDayDynamicFeedbackEvent.feedbackLongType", asTextValue},
}

// stressShareFields are get_daily's stress_share parts: Garmin's fractions as
// whole percentages.
var stressShareFields = []field{
	{"rest", "stress.restProportion", asPercent},
	{"low", "stress.lowStressProportion", asPercent},
	{"medium", "stress.mediumStressProportion", asPercent},
	{"high", "stress.highStressProportion", asPercent},
	{"activity", "stress.activityProportion", asPercent},
}

// hrvFields are get_hrv's fields besides date.
var hrvFields = []field{
	{"last_night_avg", "lastNightAvg", asNumber},
	{"weekly_avg", "weeklyAvg", asNumber},
	{"last_night_5min_high", "lastNight5MinHigh", asNumber},
	{"baseline_low_upper", "baseline.lowUpper", asNumber},
	{"baseline_balanced_low", "baseline.balancedLow", asNumber},
	{"baseline_balanced_upper", "baseline.balancedUpper", asNumber},
	{"status", "status", asTextValue},
	{"feedback", "feedbackPhrase", asTextValue},
}

// vo2maxFields are get_vo2max's fields besides date.
var vo2maxFields = []field{
	{"vo2max", "generic.vo2MaxPreciseValue", asNumber},
	{"sport", "generic.sport", asTextValue},
	{"sub_sport", "generic.subSport", asTextValue},
	{"cycling_vo2max", "cycling.vo2MaxPreciseValue", asNumber},
}

// sleepFields are get_sleep's fields besides date, start and end.
var sleepFields = []field{
	{"sleep", "sleepTimeSeconds", asClock},
	{"nap", "napTimeSeconds", asClock},
	{"score", "sleepScores.overall.value", asNumber},
	{"score_label", "sleepScores.overall.qualifierKey", asTextValue},
	{"avg_hr", "avgHeartRate", asNumber},
	{"spo2_avg", "averageSpO2Value", asNumber},
	{"spo2_low", "lowestSpO2Value", asNumber},
	{"resp_avg", "averageRespirationValue", asNumber},
	{"resp_low", "lowestRespirationValue", asNumber},
	{"resp_high", "highestRespirationValue", asNumber},
	{"avg_stress", "avgSleepStress", asNumber},
	{"feedback", "sleepScoreFeedback", asTextValue},
	{"insight", "sleepScoreInsight", asTextValue},
	{"personal_insight", "sleepScorePersonalizedInsight", asTextValue},
}

// isHealthBookkeeping reports a health key that only identifies records,
// people or devices: id, uuid and any *Id, *ID, *PK or *Pk key.
func isHealthBookkeeping(key string) bool {
	if key == "id" || key == "uuid" || isPrivate(key) {
		return true
	}
	for _, suffix := range []string{"Id", "ID", "PK", "Pk"} {
		if strings.HasSuffix(key, suffix) {
			return true
		}
	}
	return false
}

// healthFull is the walk for full health records: Garmin's own keys, without
// bookkeeping. Sleep keeps its stage timeline (`sleepLevels`) and drops the
// per-minute series lists.
var (
	healthFull = cleaner{drop: isHealthBookkeeping}
	sleepFull  = cleaner{
		drop:      isHealthBookkeeping,
		dropLists: true,
		keepLists: map[string]bool{"sleepLevels": true},
	}
)

// rangeArguments are the ranged health tools' arguments.
type rangeArguments struct {
	From string `json:"from"`
	To   string `json:"to"`
	Full bool   `json:"full"`
}

// shallowItem maps one stored day for the model.
type shallowItem func(item map[string]any, rec record)

// healthList reads kind over the arguments' range. Each item carries the day
// as date; full items are the cleaned stored record when full is set.
func (tools *dataTools) healthList(
	ctx context.Context,
	arguments string,
	kind string,
	key string,
	full *cleaner,
	shallow shallowItem,
) (any, error) {
	var parsed rangeArguments
	if err := llmtools.DecodeArguments(arguments, &parsed); err != nil {
		return nil, err
	}
	days, err := llmtools.CheckRange(parsed.From, parsed.To)
	if err != nil {
		return nil, err
	}
	stored, err := HealthDays(ctx, tools.database, kind, days.From, days.To)
	if err != nil {
		return nil, err
	}
	list := llmtools.List{Key: key, Items: make([]map[string]any, 0, len(stored))}
	for _, day := range stored {
		rec, err := decodeRecord(day.Raw)
		if err != nil {
			return nil, err
		}
		item := map[string]any{}
		if parsed.Full && full != nil {
			cleaned, _ := full.clean(map[string]any(rec)).(map[string]any) // nothing left: date only
			maps.Copy(item, cleaned)
		} else {
			shallow(item, rec)
		}
		item["date"] = day.Day
		list.Items = append(list.Items, item)
	}
	return list, nil
}

func (tools *dataTools) getSleep(ctx context.Context, _ int64, arguments string) (any, error) {
	asLocal := numeric(func(ms float64) any { return formatters.LocalTime(time.UnixMilli(int64(ms)).In(tools.location)) })
	times := []field{{"start", "sleepStartTimestampGMT", asLocal}, {"end", "sleepEndTimestampGMT", asLocal}}
	return tools.healthList(ctx, arguments, kindSleep, "nights", &sleepFull, func(item map[string]any, rec record) {
		pickInto(item, rec, times)
		pickInto(item, rec, sleepFields)
	})
}

func (tools *dataTools) getDaily(ctx context.Context, _ int64, arguments string) (any, error) {
	return tools.healthList(ctx, arguments, kindDaily, "days", &healthFull, func(item map[string]any, rec record) {
		pickInto(item, rec, dailyFields)
		if share := pickInto(map[string]any{}, rec, stressShareFields); len(share) > 0 {
			item["stress_share"] = share
		}
	})
}

// getHRV and getVO2Max keep nothing beyond their picked fields, so full is
// the same as shallow.
func (tools *dataTools) getHRV(ctx context.Context, _ int64, arguments string) (any, error) {
	return tools.healthList(ctx, arguments, kindHRV, "days", nil, func(item map[string]any, rec record) {
		pickInto(item, rec, hrvFields)
	})
}

func (tools *dataTools) getVO2Max(ctx context.Context, _ int64, arguments string) (any, error) {
	return tools.healthList(ctx, arguments, kindVO2Max, "days", nil, func(item map[string]any, rec record) {
		pickInto(item, rec, vo2maxFields)
	})
}
