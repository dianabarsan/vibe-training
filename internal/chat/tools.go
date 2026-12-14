// Package chat answers questions about the owner's Garmin data with an LLM.
// This file holds the data tools the model calls: their registry, argument
// checks and the result size cut.
package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
	"github.com/dianabarsan/vibe-training/internal/search"
)

const (
	// maxResultBytes caps the JSON text, in bytes, one tool result sends to the model.
	maxResultBytes = 20000
	// maxRangeDays caps a from-to range, both days counted.
	maxRangeDays = 366
	// cutNote tells the model that a list was cut.
	cutNote = "result cut; narrow the range"
)

// dateRule is the part of every ranged tool's description about dates.
const dateRule = "`from` and `to` are local dates YYYY-MM-DD, both required and inclusive, at most 366 days, counting both ends."

// ToolResult is one tool call's outcome. Content is the JSON text sent to the
// model; ErrCode is empty on success. A cut result carries both its data and
// ErrCode truncated.
type ToolResult struct {
	Content    string
	ErrCode    string
	ErrMessage string
	// Memory is the change a successful remember or forget makes; it is saved
	// in the same transaction as the tool row. nil for every other result.
	Memory *db.MemoryChange
}

// Tools reads the owner's stored Garmin data and memory for the model.
type Tools struct {
	database *db.DB
	location *time.Location
	now      func() time.Time
	searcher Searcher
	cutoff   float64
}

// NewTools returns the tools over db. location is the owner's zone, used for
// times Garmin stores as epoch milliseconds and for dates shown to the model.
// now is the clock remember uses for an entry without a date. search_past
// embeds its query with searcher and keeps hits scoring above cutoff.
func NewTools(
	database *db.DB,
	location *time.Location,
	now func() time.Time,
	searcher Searcher,
	cutoff float64,
) *Tools {
	return &Tools{
		database: database,
		location: location,
		now:      now,
		searcher: searcher,
		cutoff:   cutoff,
	}
}

func init() {
	llmtools.Register(buildTools)
}

// buildTools is chat's tool builder: the data, memory and search tools over
// env's database. search_past embeds its query with model.
func buildTools(env llmtools.Env, model llmconnector.Model, _ garminconnector.Garmin) []llmtools.Tool {
	searcher := search.NewEmbedder(env.DB, model, env.Config.EmbeddingModel, env.Now)
	return NewTools(env.DB, env.Config.Location, env.Now, searcher, env.Config.SearchCutoff).List()
}

// List returns the tools for the model, in the order it sees them.
func (tools *Tools) List() []llmtools.Tool {
	list := make([]llmtools.Tool, 0, len(toolSpecs))
	for _, spec := range toolSpecs {
		run := spec.run
		list = append(list, llmtools.Tool{
			Spec: llmconnector.Tool{
				Name:        spec.name,
				Description: spec.description,
				Parameters:  json.RawMessage(spec.parameters),
			},
			Run: func(ctx context.Context, chatID int64, arguments string) (any, error) {
				return run(tools, ctx, chatID, arguments)
			},
		})
	}
	return list
}

// handler runs one tool on its raw arguments and returns its result body.
// chatID is the chat the call belongs to.
type handler func(tools *Tools, ctx context.Context, chatID int64, arguments string) (any, error)

// toolSpec is one tool as the model sees it, with its handler.
type toolSpec struct {
	name, description, parameters string
	run                           handler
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

// toolSpecs lists the tools in the order the model sees them.
var toolSpecs = []toolSpec{
	{
		name: "list_activities",
		description: "Lists activities, oldest first. " + dateRule + " Optional `type` is a Garmin type key; " +
			"a parent key also matches its child types (running includes trail_running and treadmill_running). " +
			"Each item: id, start (local YYYY-MM-DD HH:MM:SS), type, name, distance_km, duration (h:mm:ss), " +
			"avg_hr (bpm), pace_min_km (m:ss per km, runs only), training_load, aerobic_te, place. " +
			"Missing values are left out.",
		parameters: `{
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
}`,
		run: (*Tools).listActivities,
	},
	{
		name: "get_activity",
		description: "Returns one activity by id (from list_activities). Runs: start/end (local), distance_km, " +
			"durations (h:mm:ss), pace and grade-adjusted pace (m:ss per km), heart rate (bpm) and time in " +
			"HR zones, training effect, cadence, stride, power (W), fastest 1k/mile/5k, elevation (m), " +
			"temperature (°C), body battery change, run/walk parts; `full: true` adds per-km splits. " +
			"Strength: exercises with sets, reps, max_weight_kg, volume_kg. Other types: Garmin's fields in " +
			"snake_case, distance in km, durations h:mm:ss, speeds as pace (m:ss per km) (vertical speed stays in m/s). " +
			"Missing values are left out.",
		parameters: `{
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
}`,
		run: (*Tools).getActivity,
	},
	{
		name: "get_sleep",
		description: "Returns nights; `date` is the day the night ends. " + dateRule + " Each night: start and " +
			"end (local YYYY-MM-DD HH:MM:SS), sleep and nap (h:mm:ss), score (0-100), score_label, avg_hr (bpm), " +
			"spo2_avg and spo2_low (%), resp_avg, resp_low, resp_high (breaths/min), avg_stress (0-100), " +
			"feedback, insight, personal_insight. `full: true` returns Garmin's stored night instead (its own " +
			"key names, seconds and epoch milliseconds).",
		parameters: rangeParameters,
		run:        (*Tools).getSleep,
	},
	{
		name: "get_daily",
		description: "Returns daily summaries. " + dateRule + " Each day: steps, floors_up, floors_down, " +
			"calories_total, calories_active, calories_resting (kcal), hr_resting, hr_min, hr_max (bpm), " +
			"intensity_min_moderate and intensity_min_vigorous (minutes), resp_avg, resp_min, resp_max " +
			"(breaths/min), stress_avg and stress_max (0-100), stress_label, stress_share (% of the day: rest, " +
			"low, medium, high, activity), body_battery_min, _max, _charged, _drained, _latest (0-100), " +
			"body_battery_feedback. `full: true` returns Garmin's stored day instead (its own key names).",
		parameters: rangeParameters,
		run:        (*Tools).getDaily,
	},
	{
		name: "get_hrv",
		description: "Returns overnight heart rate variability per day, in ms. " + dateRule + " Each day: " +
			"last_night_avg, weekly_avg, last_night_5min_high, baseline_low_upper, baseline_balanced_low, " +
			"baseline_balanced_upper, status, feedback. `full` adds nothing.",
		parameters: rangeParameters,
		run:        (*Tools).getHRV,
	},
	{
		name: "get_vo2max",
		description: "Returns VO2max (ml/kg/min) on the days Garmin updated it. " + dateRule + " Each day: " +
			"vo2max, sport, sub_sport, cycling_vo2max (when there is one). `full` adds nothing.",
		parameters: rangeParameters,
		run:        (*Tools).getVO2Max,
	},
	memorySpecs[0],
	memorySpecs[1],
	memorySpecs[2],
	searchSpecs[0],
	searchSpecs[1],
}

// Toolbox runs the tools chat is given, whichever feature they come from.
type Toolbox struct {
	tools []llmtools.Tool
}

// NewToolbox returns a toolbox over tools.
func NewToolbox(tools []llmtools.Tool) *Toolbox {
	return &Toolbox{tools: tools}
}

// Definitions returns what the model sees of every tool.
func (toolbox *Toolbox) Definitions() []llmconnector.Tool {
	definitions := make([]llmconnector.Tool, 0, len(toolbox.tools))
	for _, tool := range toolbox.tools {
		definitions = append(definitions, tool.Spec)
	}
	return definitions
}

// typeList returns the stored activity type keys with their counts
// ("running (12), strength_training (4)") for the system prompt.
func typeList(ctx context.Context, database *db.DB) (string, error) {
	types, err := database.ActivityTypes(ctx)
	if err != nil {
		return "", fmt.Errorf("activity types: %w", err)
	}
	return strings.Join(typeCountLabels(types), ", "), nil
}

// typeCountLabels formats the stored type counts for the model. A parent key
// shows its own count and the total with its children, because the filter
// matches children too.
func typeCountLabels(types []db.TypeCount) []string {
	totals := make(map[string]int, len(types))
	hasChildren := make(map[string]bool, len(types))
	for _, typeCount := range types {
		totals[typeCount.Key] += typeCount.Count
		if typeCount.ParentKey != "" && typeCount.ParentKey != typeCount.Key {
			totals[typeCount.ParentKey] += typeCount.Count
			hasChildren[typeCount.ParentKey] = true
		}
	}
	labels := make([]string, 0, len(types))
	for _, typeCount := range types {
		if hasChildren[typeCount.Key] {
			labels = append(
				labels,
				fmt.Sprintf(
					"%s (%d; %d incl. children)",
					typeCount.Key,
					typeCount.Count,
					totals[typeCount.Key],
				),
			)
			continue
		}
		labels = append(labels, fmt.Sprintf("%s (%d)", typeCount.Key, typeCount.Count))
	}
	return labels
}

// Run runs the named tool on its JSON arguments. It never fails: problems come
// back as a result with an error code and {"error": "..."} as content.
// chatID is the chat the call belongs to; search_past leaves it out.
func (toolbox *Toolbox) Run(ctx context.Context, chatID int64, name, arguments string) ToolResult {
	for _, tool := range toolbox.tools {
		if tool.Spec.Name != name {
			continue
		}

		body, err := tool.Run(ctx, chatID, arguments)
		if err != nil {
			return errorResult(err)
		}

		if change, ok := body.(memoryResult); ok {
			result := encodeResult(change.body)
			result.Memory = &change.change
			return result
		}
		return encodeResult(body)
	}
	return errorResult(llmtools.Failed(llmtools.CodeUnknownTool, "unknown tool %q", name))
}

// readFailedText is all the model learns of a store read failure; the cause
// stays in ErrMessage.
const readFailedText = "reading the stored data failed"

// errorResult turns err into a result. An error that isn't a toolError is a
// store read failure.
func errorResult(err error) ToolResult {
	failure, ok := errors.AsType[*llmtools.Error](err)
	if !ok {
		content := errorContent(readFailedText)
		return ToolResult{Content: content, ErrCode: llmtools.CodeReadFailed, ErrMessage: readFailedText + ": " + err.Error()}
	}
	return ToolResult{Content: errorContent(failure.Message), ErrCode: failure.Code, ErrMessage: failure.Message}
}

// errorContent is the {"error": message} body the model reads.
func errorContent(message string) string {
	content, _ := json.Marshal(map[string]string{"error": message}) // a string map always encodes
	return string(content)
}

// listResult is a ranged tool's body: one named list of items.
type listResult struct {
	key   string
	items []map[string]any
	// cutHint ends the cut texts; "" means the ranged tools' "narrow the range".
	cutHint string
	// fields are the body's other top-level fields, kept whole when the list is cut.
	fields map[string]any
}

// object is the list's JSON body: its fields, items under key and the note
// when there is one.
func (list listResult) object(items []json.RawMessage, note string) map[string]any {
	object := maps.Clone(list.fields)
	if object == nil {
		object = map[string]any{}
	}
	object[list.key] = items
	if note != "" {
		object["note"] = note
	}
	return object
}

// hint returns what the cut texts tell the model to do.
func (list listResult) hint() string {
	if list.cutHint == "" {
		return "narrow the range"
	}
	return list.cutHint
}

// encodeResult encodes body as JSON, cutting a list that doesn't fit.
func encodeResult(body any) ToolResult {
	if list, ok := body.(listResult); ok {
		return encodeList(list)
	}
	content, err := json.Marshal(body)
	if err != nil {
		return errorResult(err)
	}
	if len(content) > maxResultBytes {
		message := fmt.Sprintf("the result is %d bytes, over the %d limit", len(content), maxResultBytes)
		cut, _ := json.Marshal(map[string]string{"error": message, "note": cutNote}) // a string map always encodes
		return ToolResult{Content: string(cut), ErrCode: llmtools.CodeTruncated, ErrMessage: message}
	}
	return ToolResult{Content: string(content)}
}

// encodeList encodes {"<key>": [items]}. When that is over maxResultBytes it
// keeps the newest whole items that fit, adds the cut note and reports
// truncated.
func encodeList(list listResult) ToolResult {
	encoded := make([]json.RawMessage, len(list.items))
	for index, item := range list.items {
		content, err := json.Marshal(item)
		if err != nil {
			return errorResult(err)
		}
		encoded[index] = content
	}
	whole, err := json.Marshal(list.object(encoded, ""))
	if err != nil {
		return errorResult(err)
	}
	if len(whole) <= maxResultBytes {
		return ToolResult{Content: string(whole)}
	}
	note := "result cut; " + list.hint()
	first := newestThatFit(list, note, encoded)
	cut, err := json.Marshal(list.object(encoded[first:], note))
	if err != nil {
		return errorResult(err)
	}
	message := fmt.Sprintf(
		"result cut to the newest %d of %d items; %s",
		len(encoded)-first,
		len(encoded),
		list.hint(),
	)
	return ToolResult{
		Content:    string(cut),
		ErrCode:    llmtools.CodeTruncated,
		ErrMessage: message,
	}
}

// newestThatFit returns the index of the oldest item that still fits when the
// newest items are kept with the cut note, within maxResultBytes.
func newestThatFit(list listResult, note string, encoded []json.RawMessage) int {
	empty, _ := json.Marshal(list.object([]json.RawMessage{}, note)) // fields hold strings and numbers: always encodes
	size, first := len(empty), len(encoded)
	for first > 0 {
		next := size + len(encoded[first-1])
		if first < len(encoded) {
			next += len(",")
		}
		if next > maxResultBytes {
			break
		}
		size, first = next, first-1
	}
	return first
}

// decodeArguments decodes the model's JSON arguments into target, refusing
// unknown fields and anything after the object.
func decodeArguments(arguments string, target any) error {
	decoder := json.NewDecoder(strings.NewReader(arguments))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return llmtools.Failed(llmtools.CodeBadArguments, "arguments are not the expected JSON object: %v", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return llmtools.Failed(llmtools.CodeBadArguments, "arguments have extra content after the JSON object")
	}
	return nil
}

// dayRange is a checked from-to range of local days.
type dayRange struct {
	from, to string
}

// checkRange checks a from-to range: both present, real dates, from <= to,
// at most maxRangeDays days counting both ends.
func checkRange(from, to string) (dayRange, error) {
	if from == "" || to == "" {
		return dayRange{}, llmtools.Failed(llmtools.CodeBadArguments, "from and to are both required (YYYY-MM-DD)")
	}
	first, err := time.Parse(time.DateOnly, from)
	if err != nil {
		return dayRange{}, llmtools.Failed(llmtools.CodeBadRange, "from %q is not a date in YYYY-MM-DD form", from)
	}
	last, err := time.Parse(time.DateOnly, to)
	if err != nil {
		return dayRange{}, llmtools.Failed(llmtools.CodeBadRange, "to %q is not a date in YYYY-MM-DD form", to)
	}
	if last.Before(first) {
		return dayRange{}, llmtools.Failed(llmtools.CodeBadRange, "from %s is after to %s", from, to)
	}
	if days := int(last.Sub(first).Hours()/24) + 1; days > maxRangeDays {
		return dayRange{}, llmtools.Failed(llmtools.CodeBadRange, "the range is %d days; at most %d", days, maxRangeDays)
	}
	return dayRange{from: from, to: to}, nil
}
