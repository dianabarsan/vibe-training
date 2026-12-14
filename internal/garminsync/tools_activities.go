package garminsync

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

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
var listFields = []field{
	{"name", "activityName", asTextValue},
	{"distance_km", "distance", asKm},
	{"duration", "duration", asClock},
	{"avg_hr", "averageHR", asNumber},
	{"training_load", "activityTrainingLoad", asNumber},
	{"aerobic_te", "aerobicTrainingEffect", asNumber},
	{"place", "locationName", asTextValue},
}

// effectFields are the training effect fields runs and strength share.
var effectFields = []field{
	{"aerobic_te", "aerobicTrainingEffect", asNumber},
	{"anaerobic_te", "anaerobicTrainingEffect", asNumber},
	{"te_label", "trainingEffectLabel", asTextValue},
	{"training_load", "activityTrainingLoad", asNumber},
	{"aerobic_te_message", "aerobicTrainingEffectMessage", asTextValue},
	{"anaerobic_te_message", "anaerobicTrainingEffectMessage", asTextValue},
}

// heartFields are the heart rate fields runs and strength share.
var heartFields = []field{
	{"avg_hr", "averageHR", asNumber},
	{"max_hr", "maxHR", asNumber},
	{"hr_zone_1", "hrTimeInZone_1", asClock},
	{"hr_zone_2", "hrTimeInZone_2", asClock},
	{"hr_zone_3", "hrTimeInZone_3", asClock},
	{"hr_zone_4", "hrTimeInZone_4", asClock},
	{"hr_zone_5", "hrTimeInZone_5", asClock},
}

// commonFields start every run and strength result.
var commonFields = []field{
	{"name", "activityName", asTextValue},
	{"duration", "duration", asClock},
	{"calories", "calories", asNumber},
	{"body_battery_change", "differenceBodyBattery", asNumber},
}

// runFields are the run rule's fields besides id, start, end, type and run_walk.
var runFields = []field{
	{"place", "locationName", asTextValue},
	{"distance_km", "distance", asKm},
	{"moving_time", "movingDuration", asClock},
	{"elapsed_time", "elapsedDuration", asClock},
	{"pace_min_km", "averageSpeed", asPace},
	{"gap_min_km", "avgGradeAdjustedSpeed", asPace},
	{"max_speed_min_km", "maxSpeed", asPace},
	{"cadence_avg", "averageRunningCadenceInStepsPerMinute", asNumber},
	{"cadence_max", "maxRunningCadenceInStepsPerMinute", asNumber},
	{"stride_m", "avgStrideLength", asMetresCm},
	{"ground_contact_ms", "avgGroundContactTime", asNumber},
	{"vertical_oscillation_cm", "avgVerticalOscillation", asNumber},
	{"vertical_ratio", "avgVerticalRatio", asNumber},
	{"power_avg", "avgPower", asNumber},
	{"power_max", "maxPower", asNumber},
	{"power_norm", "normPower", asNumber},
	{"power_zone_1", "powerTimeInZone_1", asClock},
	{"power_zone_2", "powerTimeInZone_2", asClock},
	{"power_zone_3", "powerTimeInZone_3", asClock},
	{"power_zone_4", "powerTimeInZone_4", asClock},
	{"power_zone_5", "powerTimeInZone_5", asClock},
	{"fastest_1k", "fastestSplit_1000", asClock},
	{"fastest_mile", "fastestSplit_1609", asClock},
	{"fastest_5k", "fastestSplit_5000", asClock},
	{"elev_gain_m", "elevationGain", asNumber},
	{"elev_loss_m", "elevationLoss", asNumber},
	{"elev_min_m", "minElevation", asNumber},
	{"elev_max_m", "maxElevation", asNumber},
	{"resp_avg", "avgRespirationRate", asNumber},
	{"resp_min", "minRespirationRate", asNumber},
	{"resp_max", "maxRespirationRate", asNumber},
	{"intensity_min_moderate", "moderateIntensityMinutes", asNumber},
	{"intensity_min_vigorous", "vigorousIntensityMinutes", asNumber},
	{"temp_min_c", "minTemperature", asNumber},
	{"temp_max_c", "maxTemperature", asNumber},
	{"lap_count", "lapCount", asNumber},
}

// strengthFields are the strength rule's fields besides the shared ones and exercises.
var strengthFields = []field{
	{"total_sets", "totalSets", asNumber},
	{"total_reps", "totalReps", asNumber},
}

// exerciseFields map one summarizedExerciseSets entry: weights in grams,
// durations in milliseconds.
var exerciseFields = []field{
	{"category", "category", asTextValue},
	{"sub_category", "subCategory", asTextValue},
	{"sets", "sets", asNumber},
	{"reps", "reps", asNumber},
	{"max_weight_kg", "maxWeight", asKgGrams},
	{"volume_kg", "volume", asKgGrams},
	{"duration", "duration", asClockMs},
}

// runWalkKinds maps Garmin's run/walk split summary types to our names.
var runWalkKinds = map[string]string{"RWD_RUN": "run", "RWD_WALK": "walk", "RWD_STAND": "stand"}

// runWalkFields map one run/walk split summary.
var runWalkFields = []field{
	{"count", "noOfSplits", asNumber},
	{"distance_km", "distance", asKm},
	{"duration", "duration", asClock},
	{"pace_min_km", "averageSpeed", asPace},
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
	activities, err := ActivitiesBetween(ctx, tools.database, days.From, days.To, parsed.Type)
	if err != nil {
		return nil, err
	}
	list := llmtools.List{Key: "activities", Items: make([]map[string]any, 0, len(activities))}
	for _, activity := range activities {
		rec, err := decodeRecord(activity.Raw)
		if err != nil {
			return nil, err
		}
		item := pickInto(activityHeader(activity, rec), rec, listFields)
		if isRun(activity) {
			pickInto(item, rec, []field{{"pace_min_km", "averageSpeed", asPace}})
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
	activity, err := ActivityByID(ctx, tools.database, *parsed.ID)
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
func (tools *dataTools) activityResult(ctx context.Context, activity Activity, full bool) (map[string]any, error) {
	rec, err := decodeRecord(activity.Raw)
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
func isRun(activity Activity) bool {
	return activity.TypeKey == runTypeKey || activity.ParentTypeKey == runTypeKey
}

// activityHeader is the id, start and type every activity result starts
// with. The start is Garmin's startTimeLocal text, sent unchanged.
func activityHeader(activity Activity, rec record) map[string]any {
	header := map[string]any{"id": activity.ID, "type": activity.TypeKey}
	if start, ok := rec.at("startTimeLocal").(string); ok && start != "" {
		header["start"] = start
	}
	return header
}

// timedHeader is activityHeader plus the end and the fields runs and
// strength share.
func timedHeader(activity Activity, rec record) map[string]any {
	header := pickInto(activityHeader(activity, rec), rec, commonFields)
	pickInto(header, rec, heartFields)
	pickInto(header, rec, effectFields)
	addEnd(header, activity, rec)
	return header
}

// addEnd sets the end from Garmin's endTimeGMT, shown in the start's UTC
// offset; a missing or unreadable end is left out.
func addEnd(result map[string]any, activity Activity, rec record) {
	endText, ok := rec.at("endTimeGMT").(string)
	if !ok {
		return
	}
	if end, err := time.ParseInLocation(garminTimeLayout, endText, time.UTC); err == nil {
		result["end"] = formatters.LocalTime(end.In(activity.StartLocal.Location()))
	}
}

// runActivity is the run rule; full adds the per-km splits.
func (tools *dataTools) runActivity(ctx context.Context, activity Activity, rec record, full bool) (map[string]any, error) {
	result := pickInto(timedHeader(activity, rec), rec, runFields)
	if runWalk := runWalkParts(rec); len(runWalk) > 0 {
		result["run_walk"] = runWalk
	}
	if !full {
		return result, nil
	}
	splits, err := Splits(ctx, tools.database, activity.ID)
	if err != nil {
		return nil, fmt.Errorf("splits of %d: %w", activity.ID, err)
	}
	if len(splits) > 0 {
		result["splits"] = splitItems(splits)
	}
	return result, nil
}

// runWalkParts maps the run/walk split summaries by our kind name.
func runWalkParts(rec record) map[string]any {
	summaries, _ := rec.at("splitSummaries").([]any) // not a list: no parts
	parts := map[string]any{}
	for _, summary := range summaries {
		object, ok := summary.(map[string]any)
		if !ok {
			continue
		}
		kind, ok := runWalkKinds[fmt.Sprint(object["splitType"])]
		if ok {
			parts[kind] = pickInto(map[string]any{}, object, runWalkFields)
		}
	}
	return parts
}

// splitItems maps stored splits. avg_hr 0 means no heart rate; elevation is
// missing on splits stored before it was kept.
func splitItems(splits []Split) []map[string]any {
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
func strengthActivity(activity Activity, rec record) map[string]any {
	result := pickInto(timedHeader(activity, rec), rec, strengthFields)
	if exercises := exerciseItems(rec.at("summarizedExerciseSets")); exercises != nil {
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
			items = append(items, pickInto(map[string]any{}, object, exerciseFields))
		}
	}
	if len(items) == 0 {
		return nil
	}
	return items
}

// activityCleaner is the default rule's walk.
var activityCleaner = cleaner{
	drop:   func(key string) bool { return bookkeeping[key] || isPrivate(key) },
	rename: renameActivityKey,
}

// defaultActivity is the rule for every type but runs and strength: Garmin's
// own fields, cleaned, in snake_case, with units converted where the key
// names them, with start and end as the other rules give them. Full is the
// same.
func defaultActivity(activity Activity, rec record) map[string]any {
	cleaned, _ := activityCleaner.clean(map[string]any(rec)).(map[string]any) // nothing left: empty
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
		return "distance_km", asKm(value), true
	case key == "poolLength":
		return "pool_length_m", asMetresCm(value), true
	case key == "activityType":
		return "type", activityTypeKey(value), true
	case strings.HasSuffix(key, "InMeters"):
		return snakeCase(strings.TrimSuffix(key, "InMeters")) + "_m", value, false
	case strings.HasSuffix(key, "Speed") && key != "maxVerticalSpeed":
		return snakeCase(key) + "_min_km", asPace(value), true
	case key == "duration" || strings.HasSuffix(key, "Duration") ||
		strings.HasPrefix(key, "hrTimeInZone_") || strings.HasPrefix(key, "fastestSplit_"):
		return snakeCase(key), asClock(value), true
	default:
		return snakeCase(key), value, false
	}
}

// activityTypeKey replaces Garmin's activityType object with its type key.
func activityTypeKey(value any) any {
	object, _ := value.(map[string]any) // not an object: no type
	return object["typeKey"]
}
