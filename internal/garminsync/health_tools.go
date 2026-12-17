package garminsync

import (
	"context"
	"maps"
	"strings"
	"time"

	"github.com/dianabarsan/vibe-training/internal/formatters"
	"github.com/dianabarsan/vibe-training/internal/health"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

// Health types as the store keeps them.
const (
	typeSleep  = "sleep"
	typeDaily  = "daily"
	typeHRV    = "hrv"
	typeVO2Max = "vo2max"
)

// dailyFields are get_daily's fields besides date and stress_share.
var dailyFields = []llmtools.Field{
	{Name: "steps", Path: "movement.steps.value", Convert: llmtools.AsNumber},
	{Name: "floors_up", Path: "movement.floorsAscended.value", Convert: llmtools.AsNumber},
	{Name: "floors_down", Path: "movement.floorsDescended.value", Convert: llmtools.AsNumber},
	{Name: "calories_total", Path: "calories.burnedTotal", Convert: llmtools.AsNumber},
	{Name: "calories_active", Path: "calories.burnedActive", Convert: llmtools.AsNumber},
	{Name: "calories_resting", Path: "calories.burnedResting", Convert: llmtools.AsNumber},
	{Name: "hr_resting", Path: "heartRate.restingValue", Convert: llmtools.AsNumber},
	{Name: "hr_min", Path: "heartRate.minValue", Convert: llmtools.AsNumber},
	{Name: "hr_max", Path: "heartRate.maxValue", Convert: llmtools.AsNumber},
	{Name: "intensity_min_moderate", Path: "intensityMinutes.moderate", Convert: llmtools.AsNumber},
	{Name: "intensity_min_vigorous", Path: "intensityMinutes.vigorous", Convert: llmtools.AsNumber},
	{Name: "resp_avg", Path: "respiration.avgValue", Convert: llmtools.AsNumber},
	{Name: "resp_min", Path: "respiration.minValue", Convert: llmtools.AsNumber},
	{Name: "resp_max", Path: "respiration.maxValue", Convert: llmtools.AsNumber},
	{Name: "stress_avg", Path: "stress.avgLevel", Convert: llmtools.AsNumber},
	{Name: "stress_max", Path: "stress.maxLevel", Convert: llmtools.AsNumber},
	{Name: "stress_label", Path: "stress.qualifier", Convert: llmtools.AsTextValue},
	{Name: "body_battery_min", Path: "bodyBattery.minValue", Convert: llmtools.AsNumber},
	{Name: "body_battery_max", Path: "bodyBattery.maxValue", Convert: llmtools.AsNumber},
	{Name: "body_battery_charged", Path: "bodyBattery.chargedValue", Convert: llmtools.AsNumber},
	{Name: "body_battery_drained", Path: "bodyBattery.drainedValue", Convert: llmtools.AsNumber},
	{Name: "body_battery_latest", Path: "bodyBattery.latestValue", Convert: llmtools.AsNumber},
	{Name: "body_battery_feedback", Path: "bodyBattery.endOfDayDynamicFeedbackEvent.feedbackLongType", Convert: llmtools.AsTextValue},
}

// stressShareFields are get_daily's stress_share parts: Garmin's fractions as
// whole percentages.
var stressShareFields = []llmtools.Field{
	{Name: "rest", Path: "stress.restProportion", Convert: llmtools.AsPercent},
	{Name: "low", Path: "stress.lowStressProportion", Convert: llmtools.AsPercent},
	{Name: "medium", Path: "stress.mediumStressProportion", Convert: llmtools.AsPercent},
	{Name: "high", Path: "stress.highStressProportion", Convert: llmtools.AsPercent},
	{Name: "activity", Path: "stress.activityProportion", Convert: llmtools.AsPercent},
}

// hrvFields are get_hrv's fields besides date.
var hrvFields = []llmtools.Field{
	{Name: "last_night_avg", Path: "lastNightAvg", Convert: llmtools.AsNumber},
	{Name: "weekly_avg", Path: "weeklyAvg", Convert: llmtools.AsNumber},
	{Name: "last_night_5min_high", Path: "lastNight5MinHigh", Convert: llmtools.AsNumber},
	{Name: "baseline_low_upper", Path: "baseline.lowUpper", Convert: llmtools.AsNumber},
	{Name: "baseline_balanced_low", Path: "baseline.balancedLow", Convert: llmtools.AsNumber},
	{Name: "baseline_balanced_upper", Path: "baseline.balancedUpper", Convert: llmtools.AsNumber},
	{Name: "status", Path: "status", Convert: llmtools.AsTextValue},
	{Name: "feedback", Path: "feedbackPhrase", Convert: llmtools.AsTextValue},
}

// vo2maxFields are get_vo2max's fields besides date.
var vo2maxFields = []llmtools.Field{
	{Name: "vo2max", Path: "generic.vo2MaxPreciseValue", Convert: llmtools.AsNumber},
	{Name: "sport", Path: "generic.sport", Convert: llmtools.AsTextValue},
	{Name: "sub_sport", Path: "generic.subSport", Convert: llmtools.AsTextValue},
	{Name: "cycling_vo2max", Path: "cycling.vo2MaxPreciseValue", Convert: llmtools.AsNumber},
}

// sleepFields are get_sleep's fields besides date, start and end.
var sleepFields = []llmtools.Field{
	{Name: "sleep", Path: "sleepTimeSeconds", Convert: llmtools.AsClock},
	{Name: "nap", Path: "napTimeSeconds", Convert: llmtools.AsClock},
	{Name: "score", Path: "sleepScores.overall.value", Convert: llmtools.AsNumber},
	{Name: "score_label", Path: "sleepScores.overall.qualifierKey", Convert: llmtools.AsTextValue},
	{Name: "avg_hr", Path: "avgHeartRate", Convert: llmtools.AsNumber},
	{Name: "spo2_avg", Path: "averageSpO2Value", Convert: llmtools.AsNumber},
	{Name: "spo2_low", Path: "lowestSpO2Value", Convert: llmtools.AsNumber},
	{Name: "resp_avg", Path: "averageRespirationValue", Convert: llmtools.AsNumber},
	{Name: "resp_low", Path: "lowestRespirationValue", Convert: llmtools.AsNumber},
	{Name: "resp_high", Path: "highestRespirationValue", Convert: llmtools.AsNumber},
	{Name: "avg_stress", Path: "avgSleepStress", Convert: llmtools.AsNumber},
	{Name: "feedback", Path: "sleepScoreFeedback", Convert: llmtools.AsTextValue},
	{Name: "insight", Path: "sleepScoreInsight", Convert: llmtools.AsTextValue},
	{Name: "personal_insight", Path: "sleepScorePersonalizedInsight", Convert: llmtools.AsTextValue},
}

// isHealthBookkeeping reports a health key that only identifies records,
// people or devices: id, uuid and any *Id, *ID, *PK or *Pk key.
func isHealthBookkeeping(key string) bool {
	if key == "id" || key == "uuid" || llmtools.IsPrivate(key) {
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
	healthFull = llmtools.Cleaner{Drop: isHealthBookkeeping}
	sleepFull  = llmtools.Cleaner{
		Drop:      isHealthBookkeeping,
		DropLists: true,
		KeepLists: map[string]bool{"sleepLevels": true},
	}
)

// rangeArguments are the ranged health tools' arguments.
type rangeArguments struct {
	From string `json:"from"`
	To   string `json:"to"`
	Full bool   `json:"full"`
}

// shallowItem maps one stored day for the model.
type shallowItem func(item map[string]any, rec llmtools.Record)

// healthList reads healthType over the arguments' range. Each item carries the day
// as date; full items are the cleaned stored record when full is set.
func (tools *dataTools) healthList(
	ctx context.Context,
	arguments string,
	healthType string,
	key string,
	full *llmtools.Cleaner,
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
	stored, err := health.Days(ctx, tools.database, healthType, days.From, days.To)
	if err != nil {
		return nil, err
	}
	list := llmtools.List{Key: key, Items: make([]map[string]any, 0, len(stored))}
	for _, day := range stored {
		rec, err := llmtools.DecodeRecord(day.Raw)
		if err != nil {
			return nil, err
		}
		item := map[string]any{}
		if parsed.Full && full != nil {
			cleaned, _ := full.Clean(map[string]any(rec)).(map[string]any) // nothing left: date only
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
	asLocal := llmtools.Numeric(func(ms float64) any { return formatters.LocalTime(time.UnixMilli(int64(ms)).In(tools.location)) })
	times := []llmtools.Field{
		{Name: "start", Path: "sleepStartTimestampGMT", Convert: asLocal},
		{Name: "end", Path: "sleepEndTimestampGMT", Convert: asLocal},
	}
	return tools.healthList(ctx, arguments, typeSleep, "nights", &sleepFull, func(item map[string]any, rec llmtools.Record) {
		llmtools.PickInto(item, rec, times)
		llmtools.PickInto(item, rec, sleepFields)
	})
}

func (tools *dataTools) getDaily(ctx context.Context, _ int64, arguments string) (any, error) {
	return tools.healthList(ctx, arguments, typeDaily, "days", &healthFull, func(item map[string]any, rec llmtools.Record) {
		llmtools.PickInto(item, rec, dailyFields)
		if share := llmtools.PickInto(map[string]any{}, rec, stressShareFields); len(share) > 0 {
			item["stress_share"] = share
		}
	})
}

// getHRV and getVO2Max keep nothing beyond their picked fields, so full is
// the same as shallow.
func (tools *dataTools) getHRV(ctx context.Context, _ int64, arguments string) (any, error) {
	return tools.healthList(ctx, arguments, typeHRV, "days", nil, func(item map[string]any, rec llmtools.Record) {
		llmtools.PickInto(item, rec, hrvFields)
	})
}

func (tools *dataTools) getVO2Max(ctx context.Context, _ int64, arguments string) (any, error) {
	return tools.healthList(ctx, arguments, typeVO2Max, "days", nil, func(item map[string]any, rec llmtools.Record) {
		llmtools.PickInto(item, rec, vo2maxFields)
	})
}
