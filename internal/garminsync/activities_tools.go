package garminsync

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/formatters"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

const (
	runTypeKey      = "running"
	strengthTypeKey = "strength_training"
	// garminTimeLayout is how Garmin writes endTimeGMT.
	garminTimeLayout = time.DateTime
	// noElevation is the value Garmin stores as avgElevation when it has none.
	noElevation = -500.0
)

// listFields are list_activities' fields besides id, start, type and pace.
var listFields = []llmtools.Field{ //nolint:dupl // field table, not logic
	{Name: "name", Path: "activityName", Convert: llmtools.AsTextValue},
	{Name: "distance_km", Path: "distance", Convert: llmtools.AsKm},
	{Name: "duration", Path: "duration", Convert: llmtools.AsClock},
	{Name: "avg_hr", Path: "averageHR", Convert: llmtools.AsNumber},
	{Name: "training_load", Path: "activityTrainingLoad", Convert: llmtools.AsNumber},
	{Name: "aerobic_te", Path: "aerobicTrainingEffect", Convert: llmtools.AsNumber},
	{Name: "place", Path: "locationName", Convert: llmtools.AsTextValue},
}

// effectFields are the training effect fields runs and strength share.
var effectFields = []llmtools.Field{
	{Name: "aerobic_te", Path: "aerobicTrainingEffect", Convert: llmtools.AsNumber},
	{Name: "anaerobic_te", Path: "anaerobicTrainingEffect", Convert: llmtools.AsNumber},
	{Name: "te_label", Path: "trainingEffectLabel", Convert: llmtools.AsTextValue},
	{Name: "training_load", Path: "activityTrainingLoad", Convert: llmtools.AsNumber},
	{Name: "aerobic_te_message", Path: "aerobicTrainingEffectMessage", Convert: llmtools.AsTextValue},
	{Name: "anaerobic_te_message", Path: "anaerobicTrainingEffectMessage", Convert: llmtools.AsTextValue},
}

// heartFields are the heart rate fields runs and strength share.
var heartFields = []llmtools.Field{ //nolint:dupl // field table, not logic
	{Name: "avg_hr", Path: "averageHR", Convert: llmtools.AsNumber},
	{Name: "max_hr", Path: "maxHR", Convert: llmtools.AsNumber},
	{Name: "hr_zone_1", Path: "hrTimeInZone_1", Convert: llmtools.AsClock},
	{Name: "hr_zone_2", Path: "hrTimeInZone_2", Convert: llmtools.AsClock},
	{Name: "hr_zone_3", Path: "hrTimeInZone_3", Convert: llmtools.AsClock},
	{Name: "hr_zone_4", Path: "hrTimeInZone_4", Convert: llmtools.AsClock},
	{Name: "hr_zone_5", Path: "hrTimeInZone_5", Convert: llmtools.AsClock},
}

// commonFields start every run and strength result.
var commonFields = []llmtools.Field{
	{Name: "name", Path: "activityName", Convert: llmtools.AsTextValue},
	{Name: "duration", Path: "duration", Convert: llmtools.AsClock},
	{Name: "calories", Path: "calories", Convert: llmtools.AsNumber},
	{Name: "body_battery_change", Path: "differenceBodyBattery", Convert: llmtools.AsNumber},
}

// runFields are the run rule's fields besides id, start, end, type and run_walk.
var runFields = []llmtools.Field{
	{Name: "place", Path: "locationName", Convert: llmtools.AsTextValue},
	{Name: "distance_km", Path: "distance", Convert: llmtools.AsKm},
	{Name: "moving_time", Path: "movingDuration", Convert: llmtools.AsClock},
	{Name: "elapsed_time", Path: "elapsedDuration", Convert: llmtools.AsClock},
	{Name: "pace_min_km", Path: "averageSpeed", Convert: llmtools.AsPace},
	{Name: "gap_min_km", Path: "avgGradeAdjustedSpeed", Convert: llmtools.AsPace},
	{Name: "max_speed_min_km", Path: "maxSpeed", Convert: llmtools.AsPace},
	{Name: "cadence_avg", Path: "averageRunningCadenceInStepsPerMinute", Convert: llmtools.AsNumber},
	{Name: "cadence_max", Path: "maxRunningCadenceInStepsPerMinute", Convert: llmtools.AsNumber},
	{Name: "stride_m", Path: "avgStrideLength", Convert: llmtools.AsMetresCm},
	{Name: "ground_contact_ms", Path: "avgGroundContactTime", Convert: llmtools.AsNumber},
	{Name: "vertical_oscillation_cm", Path: "avgVerticalOscillation", Convert: llmtools.AsNumber},
	{Name: "vertical_ratio", Path: "avgVerticalRatio", Convert: llmtools.AsNumber},
	{Name: "power_avg", Path: "avgPower", Convert: llmtools.AsNumber},
	{Name: "power_max", Path: "maxPower", Convert: llmtools.AsNumber},
	{Name: "power_norm", Path: "normPower", Convert: llmtools.AsNumber},
	{Name: "power_zone_1", Path: "powerTimeInZone_1", Convert: llmtools.AsClock},
	{Name: "power_zone_2", Path: "powerTimeInZone_2", Convert: llmtools.AsClock},
	{Name: "power_zone_3", Path: "powerTimeInZone_3", Convert: llmtools.AsClock},
	{Name: "power_zone_4", Path: "powerTimeInZone_4", Convert: llmtools.AsClock},
	{Name: "power_zone_5", Path: "powerTimeInZone_5", Convert: llmtools.AsClock},
	{Name: "fastest_1k", Path: "fastestSplit_1000", Convert: llmtools.AsClock},
	{Name: "fastest_mile", Path: "fastestSplit_1609", Convert: llmtools.AsClock},
	{Name: "fastest_5k", Path: "fastestSplit_5000", Convert: llmtools.AsClock},
	{Name: "elev_gain_m", Path: "elevationGain", Convert: llmtools.AsNumber},
	{Name: "elev_loss_m", Path: "elevationLoss", Convert: llmtools.AsNumber},
	{Name: "elev_min_m", Path: "minElevation", Convert: llmtools.AsNumber},
	{Name: "elev_max_m", Path: "maxElevation", Convert: llmtools.AsNumber},
	{Name: "resp_avg", Path: "avgRespirationRate", Convert: llmtools.AsNumber},
	{Name: "resp_min", Path: "minRespirationRate", Convert: llmtools.AsNumber},
	{Name: "resp_max", Path: "maxRespirationRate", Convert: llmtools.AsNumber},
	{Name: "intensity_min_moderate", Path: "moderateIntensityMinutes", Convert: llmtools.AsNumber},
	{Name: "intensity_min_vigorous", Path: "vigorousIntensityMinutes", Convert: llmtools.AsNumber},
	{Name: "temp_min_c", Path: "minTemperature", Convert: llmtools.AsNumber},
	{Name: "temp_max_c", Path: "maxTemperature", Convert: llmtools.AsNumber},
	{Name: "lap_count", Path: "lapCount", Convert: llmtools.AsNumber},
}

// strengthFields are the strength rule's fields besides the shared ones and exercises.
var strengthFields = []llmtools.Field{
	{Name: "total_sets", Path: "totalSets", Convert: llmtools.AsNumber},
	{Name: "total_reps", Path: "totalReps", Convert: llmtools.AsNumber},
}

// exerciseFields map one summarizedExerciseSets entry: weights in grams,
// durations in milliseconds.
var exerciseFields = []llmtools.Field{ //nolint:dupl // field table, not logic
	{Name: "category", Path: "category", Convert: llmtools.AsTextValue},
	{Name: "sub_category", Path: "subCategory", Convert: llmtools.AsTextValue},
	{Name: "sets", Path: "sets", Convert: llmtools.AsNumber},
	{Name: "reps", Path: "reps", Convert: llmtools.AsNumber},
	{Name: "max_weight_kg", Path: "maxWeight", Convert: llmtools.AsKgGrams},
	{Name: "volume_kg", Path: "volume", Convert: llmtools.AsKgGrams},
	{Name: "duration", Path: "duration", Convert: llmtools.AsClockMs},
}

// runWalkKinds maps Garmin's run/walk split summary types to our names.
var runWalkKinds = map[string]string{"RWD_RUN": "run", "RWD_WALK": "walk", "RWD_STAND": "stand"}

// runWalkFields map one run/walk split summary.
var runWalkFields = []llmtools.Field{
	{Name: "count", Path: "noOfSplits", Convert: llmtools.AsNumber},
	{Name: "distance_km", Path: "distance", Convert: llmtools.AsKm},
	{Name: "duration", Path: "duration", Convert: llmtools.AsClock},
	{Name: "pace_min_km", Path: "averageSpeed", Convert: llmtools.AsPace},
}

// bookkeeping are the Garmin activity keys the default rule drops: they say
// nothing about the training.
var bookkeeping = map[string]bool{
	"privacy":                true,
	"eventType":              true,
	"activityUUID":           true,
	"beginTimestamp":         true,
	"startTimeLocal":         true,
	"startTimeGMT":           true,
	"endTimeLocal":           true,
	"endTimeGMT":             true,
	"sportTypeId":            true,
	"manufacturer":           true,
	"isFavorite":             true,
	"favorite":               true,
	"hasImages":              true,
	"hasVideo":               true,
	"isParent":               true,
	"parent":                 true,
	"autoCalcCalories":       true,
	"isAutoCalcCalories":     true,
	"elevationCorrected":     true,
	"isElevationCorrected":   true,
	"decoDive":               true,
	"isDecoDive":             true,
	"summarizedDiveInfo":     true,
	"qualifyingDive":         true,
	"manualActivity":         true,
	"isManualActivity":       true,
	"pr":                     true,
	"isPR":                   true,
	"waterEstimated":         true,
	"packWeightCalories":     true,
	"minActivityLapDuration": true,
	"userProfileId":          true,
	"deviceId":               true,
	"timeZoneId":             true,
}

// listArguments are list_activities' arguments.
type listArguments struct {
	From string `json:"from"`
	To   string `json:"to"`
	Type string `json:"type"`
}

func (tools *dataTools) listActivities(ctx context.Context, _ int64, arguments string) (any, error) {
	var parsed listArguments
	if err := llmtools.DecodeArguments(arguments, &parsed); err != nil {
		return nil, err
	}
	days, err := llmtools.CheckRange(parsed.From, parsed.To)
	if err != nil {
		return nil, err
	}
	found, err := activities.Between(ctx, tools.database, days.From, days.To, parsed.Type)
	if err != nil {
		return nil, err
	}
	list := llmtools.List{Key: "activities", Items: make([]map[string]any, 0, len(found))}
	for _, activity := range found {
		rec, err := llmtools.DecodeRecord(activity.Raw)
		if err != nil {
			return nil, err
		}
		item := llmtools.PickInto(activityHeader(activity, rec), rec, listFields)
		if isRun(activity) {
			llmtools.PickInto(item, rec, []llmtools.Field{{Name: "pace_min_km", Path: "averageSpeed", Convert: llmtools.AsPace}})
		}
		list.Items = append(list.Items, item)
	}
	return list, nil
}

// activityArguments are get_activity's arguments.
type activityArguments struct {
	ID   *int64 `json:"id"`
	Full bool   `json:"full"`
}

func (tools *dataTools) getActivity(ctx context.Context, _ int64, arguments string) (any, error) {
	var parsed activityArguments
	if err := llmtools.DecodeArguments(arguments, &parsed); err != nil {
		return nil, err
	}
	if parsed.ID == nil {
		return nil, llmtools.Failed(llmtools.CodeBadArguments, "id is required")
	}
	activity, err := activities.ByID(ctx, tools.database, *parsed.ID)
	if errors.Is(err, db.ErrNotFound) {
		return nil, llmtools.Failed(llmtools.CodeNotFound, "no activity with id %d", *parsed.ID)
	}
	if err != nil {
		return nil, err
	}
	result, err := tools.activityResult(ctx, activity, parsed.Full)
	if err != nil {
		return nil, err
	}
	return map[string]any{"activity": result}, nil
}

// activityResult applies the rule for the activity's type.
func (tools *dataTools) activityResult(ctx context.Context, activity activities.Activity, full bool) (map[string]any, error) {
	rec, err := llmtools.DecodeRecord(activity.Raw)
	if err != nil {
		return nil, err
	}
	switch {
	case isRun(activity):
		return tools.runActivity(ctx, activity, rec, full)
	case activity.TypeKey == strengthTypeKey:
		return strengthActivity(activity, rec), nil
	default:
		return defaultActivity(activity, rec), nil
	}
}

// isRun reports whether activity takes the run rule: running or one of its
// child types.
func isRun(activity activities.Activity) bool {
	return activity.TypeKey == runTypeKey || activity.ParentTypeKey == runTypeKey
}

// activityHeader is the id, start and type every activity result starts
// with. The start is Garmin's startTimeLocal text, sent unchanged.
func activityHeader(activity activities.Activity, rec llmtools.Record) map[string]any {
	header := map[string]any{"id": activity.ID, "type": activity.TypeKey}
	if start, ok := rec.At("startTimeLocal").(string); ok && start != "" {
		header["start"] = start
	}
	return header
}

// timedHeader is activityHeader plus the end and the fields runs and
// strength share.
func timedHeader(activity activities.Activity, rec llmtools.Record) map[string]any {
	header := llmtools.PickInto(activityHeader(activity, rec), rec, commonFields)
	llmtools.PickInto(header, rec, heartFields)
	llmtools.PickInto(header, rec, effectFields)
	addEnd(header, activity, rec)
	return header
}

// addEnd sets the end from Garmin's endTimeGMT, shown in the start's UTC
// offset; a missing or unreadable end is left out.
func addEnd(result map[string]any, activity activities.Activity, rec llmtools.Record) {
	endText, ok := rec.At("endTimeGMT").(string)
	if !ok {
		return
	}
	if end, err := time.ParseInLocation(garminTimeLayout, endText, time.UTC); err == nil {
		result["end"] = formatters.LocalTime(end.In(activity.StartLocal.Location()))
	}
}

// runActivity is the run rule; full adds the per-km splits.
func (tools *dataTools) runActivity(ctx context.Context, activity activities.Activity, rec llmtools.Record, full bool) (map[string]any, error) {
	result := llmtools.PickInto(timedHeader(activity, rec), rec, runFields)
	if runWalk := runWalkParts(rec); len(runWalk) > 0 {
		result["run_walk"] = runWalk
	}
	if !full {
		return result, nil
	}
	splits, err := activities.Splits(ctx, tools.database, activity.ID)
	if err != nil {
		return nil, fmt.Errorf("splits of %d: %w", activity.ID, err)
	}
	if len(splits) > 0 {
		result["splits"] = splitItems(splits)
	}
	return result, nil
}

// runWalkParts maps the run/walk split summaries by our kind name.
func runWalkParts(rec llmtools.Record) map[string]any {
	summaries, _ := rec.At("splitSummaries").([]any) // not a list: no parts
	parts := map[string]any{}
	for _, summary := range summaries {
		object, ok := summary.(map[string]any)
		if !ok {
			continue
		}
		kind, ok := runWalkKinds[fmt.Sprint(object["splitType"])]
		if ok {
			parts[kind] = llmtools.PickInto(map[string]any{}, object, runWalkFields)
		}
	}
	return parts
}

// splitItems maps stored splits. avg_hr 0 means no heart rate; elevation is
// missing on splits stored before it was kept.
func splitItems(splits []activities.Split) []map[string]any {
	items := make([]map[string]any, 0, len(splits))
	for _, split := range splits {
		item := map[string]any{"km": split.Index, "duration": formatters.Clock(split.DurationS)}
		if split.DurationS > 0 {
			if splitPace := formatters.Pace(split.DistanceM / split.DurationS); splitPace != nil {
				item["pace_min_km"] = splitPace
			}
		}
		if split.AvgHR > 0 {
			item["avg_hr"] = formatters.Round2(split.AvgHR)
		}
		if split.ElevGainM.Valid {
			item["elev_gain_m"] = formatters.Round2(split.ElevGainM.V)
		}
		if split.Partial {
			item["distance_km"] = formatters.Kilometres(split.DistanceM)
			item["partial"] = true
		}
		items = append(items, item)
	}
	return items
}

// strengthActivity is the strength rule. Full is the same.
func strengthActivity(activity activities.Activity, rec llmtools.Record) map[string]any {
	result := llmtools.PickInto(timedHeader(activity, rec), rec, strengthFields)
	if exercises := exerciseItems(rec.At("summarizedExerciseSets")); exercises != nil {
		result["exercises"] = exercises
	}
	return result
}

// exerciseItems maps Garmin's summarizedExerciseSets; nil when there are none.
func exerciseItems(value any) any {
	sets, _ := value.([]any) // not a list: no exercises
	items := make([]any, 0, len(sets))
	for _, set := range sets {
		if object, ok := set.(map[string]any); ok {
			items = append(items, llmtools.PickInto(map[string]any{}, object, exerciseFields))
		}
	}
	if len(items) == 0 {
		return nil
	}
	return items
}

// activityCleaner is the default rule's walk.
var activityCleaner = llmtools.Cleaner{
	Drop:   func(key string) bool { return bookkeeping[key] || llmtools.IsPrivate(key) },
	Rename: renameActivityKey,
}

// defaultActivity is the rule for every type but runs and strength: Garmin's
// own fields, cleaned, in snake_case, with units converted where the key
// names them, with start and end as the other rules give them. Full is the
// same.
func defaultActivity(activity activities.Activity, rec llmtools.Record) map[string]any {
	cleaned, _ := activityCleaner.Clean(map[string]any(rec)).(map[string]any) // nothing left: empty
	result := activityHeader(activity, rec)
	maps.Copy(result, cleaned)
	addEnd(result, activity, rec)
	return result
}

// renameActivityKey maps one Garmin activity key and value for the default rule.
func renameActivityKey(key string, value any) (string, any, bool) {
	switch {
	case key == "activityId":
		return "id", value, false
	case key == "activityName":
		return "name", value, false
	case key == "summarizedExerciseSets":
		return "exercises", exerciseItems(value), true
	case key == "avgElevation" && value == noElevation:
		return key, nil, true
	case key == "distance":
		return "distance_km", llmtools.AsKm(value), true
	case key == "poolLength":
		return "pool_length_m", llmtools.AsMetresCm(value), true
	case key == "activityType":
		return "type", activityTypeKey(value), true
	case strings.HasSuffix(key, "InMeters"):
		return llmtools.SnakeCase(strings.TrimSuffix(key, "InMeters")) + "_m", value, false
	case strings.HasSuffix(key, "Speed") && key != "maxVerticalSpeed":
		return llmtools.SnakeCase(key) + "_min_km", llmtools.AsPace(value), true
	case key == "duration" || strings.HasSuffix(key, "Duration") ||
		strings.HasPrefix(key, "hrTimeInZone_") || strings.HasPrefix(key, "fastestSplit_"):
		return llmtools.SnakeCase(key), llmtools.AsClock(value), true
	default:
		return llmtools.SnakeCase(key), value, false
	}
}

// activityTypeKey replaces Garmin's activityType object with its type key.
func activityTypeKey(value any) any {
	object, _ := value.(map[string]any) // not an object: no type
	return object["typeKey"]
}
