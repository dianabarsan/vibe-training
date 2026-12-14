package garminsync

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"unicode"

	"github.com/dianabarsan/vibe-training/internal/formatters"
)

// record is one stored Garmin JSON object, decoded.
type record map[string]any

// decodeRecord decodes stored Garmin JSON.
func decodeRecord(raw json.RawMessage) (record, error) {
	var decoded record
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, fmt.Errorf("stored Garmin JSON: %w", err)
	}
	return decoded, nil
}

// at returns the value at a dotted path ("sleepScores.overall.value"), nil
// when any step is missing.
func (rec record) at(path string) any {
	var current any = map[string]any(rec)
	for step := range strings.SplitSeq(path, ".") {
		object, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = object[step]
	}
	return current
}

// convert turns a Garmin value into the value sent; nil leaves the field out.
type convert func(value any) any

// field picks one Garmin value into one result field.
type field struct {
	name, path string
	convert    convert
}

// pickInto sets each field found in rec on out, converted. Missing values
// and values the conversion rejects are left out.
func pickInto(out map[string]any, rec record, fields []field) map[string]any {
	for _, picked := range fields {
		if value := picked.convert(rec.at(picked.path)); value != nil {
			out[picked.name] = value
		}
	}
	return out
}

// numeric applies change to a number and rejects anything else.
func numeric(change func(float64) any) convert {
	return func(value any) any {
		number, ok := value.(float64)
		if !ok {
			return nil
		}
		return change(number)
	}
}

// Conversions used in the field tables.
var (
	asNumber    = numeric(func(number float64) any { return formatters.Round2(number) })
	asClock     = numeric(func(seconds float64) any { return formatters.Clock(seconds) })
	asPace      = numeric(formatters.Pace)
	asKm        = numeric(func(metres float64) any { return formatters.Kilometres(metres) })
	asMetresCm  = numeric(func(centimetres float64) any { return formatters.Round2(centimetres / formatters.CmPerMetre) })
	asKgGrams   = numeric(func(grams float64) any { return formatters.Round2(grams / formatters.GramsPerKg) })
	asClockMs   = numeric(func(ms float64) any { return formatters.Clock(ms / formatters.MsPerSecond) })
	asPercent   = numeric(func(fraction float64) any { return math.Round(fraction * formatters.Percent) })
	asTextValue = func(value any) any {
		if text, ok := value.(string); ok && text != "" {
			return text
		}
		return nil
	}
)

// cleaner walks a decoded Garmin record and keeps what may go to the model.
type cleaner struct {
	// drop says a key and its value never go out.
	drop func(key string) bool
	// dropLists leaves out every list except the keys in keepLists.
	dropLists bool
	// keepLists are the list keys kept even when dropLists is set.
	keepLists map[string]bool
	// rename, when set, maps a kept key and value to the sent ones. final
	// means the value is already in its sent form and isn't walked again.
	rename func(key string, value any) (name string, sent any, final bool)
}

// clean returns value without dropped keys, nulls, empty lists and empty
// objects, floats rounded to two decimals; nil when nothing is left.
func (walk cleaner) clean(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return walk.cleanObject(typed)
	case []any:
		if walk.dropLists {
			return nil
		}
		return walk.cleanList(typed)
	case float64:
		return formatters.Round2(typed)
	default:
		return value
	}
}

// cleanObject cleans each kept key of object.
func (walk cleaner) cleanObject(object map[string]any) any {
	out := make(map[string]any, len(object))
	for key, child := range object {
		if walk.drop(key) {
			continue
		}
		name, sent, final := key, child, false
		if walk.rename != nil {
			name, sent, final = walk.rename(key, child)
		}
		if !final {
			sent = walk.cleanChild(key, sent)
		}
		if sent != nil {
			out[name] = sent
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// cleanChild cleans a kept key's value. With dropLists set, only a list named
// in keepLists survives; every other list is left out.
func (walk cleaner) cleanChild(key string, value any) any {
	if list, ok := value.([]any); walk.dropLists && ok {
		if !walk.keepLists[key] {
			return nil
		}
		return walk.cleanList(list)
	}
	return walk.clean(value)
}

// cleanList cleans each item of a list, dropping empty ones.
func (walk cleaner) cleanList(list []any) any {
	kept := make([]any, 0, len(list))
	for _, item := range list {
		if cleaned := walk.clean(item); cleaned != nil {
			kept = append(kept, cleaned)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

// isPrivate reports a key holding the owner's name or a GPS position. These
// never go to the model, at any depth, shallow or full.
func isPrivate(key string) bool {
	lower := strings.ToLower(key)
	return strings.HasPrefix(lower, "owner") || strings.HasSuffix(lower, "latitude") ||
		strings.HasSuffix(lower, "longitude")
}

// snakeCase converts a Garmin camelCase key to snake_case: averageHR →
// average_hr, hrTimeInZone_1 → hr_time_in_zone_1.
func snakeCase(key string) string {
	runes := []rune(key)
	var out strings.Builder
	for index, current := range runes {
		if !unicode.IsUpper(current) {
			out.WriteRune(current)
			continue
		}
		if index > 0 {
			previous := runes[index-1]
			endsAcronym := unicode.IsUpper(previous) && index+1 < len(runes) && unicode.IsLower(runes[index+1])
			if unicode.IsLower(previous) || unicode.IsDigit(previous) || endsAcronym {
				out.WriteByte('_')
			}
		}
		out.WriteRune(unicode.ToLower(current))
	}
	return out.String()
}
