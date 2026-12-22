package llmtools

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"unicode"

	"github.com/dianabarsan/vibe-training/internal/formatters"
)

// Record is one stored JSON object (a Garmin record, say), decoded, for a
// tool to pick from or clean before it goes to the model.
type Record map[string]any

// DecodeRecord decodes stored JSON.
func DecodeRecord(raw json.RawMessage) (Record, error) {
	var decoded Record
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, fmt.Errorf("stored JSON: %w", err)
	}
	return decoded, nil
}

// At returns the value at a dotted path ("sleepScores.overall.value"), nil
// when any step is missing.
func (rec Record) At(path string) any {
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

// Convert turns a stored value into the value sent; nil leaves the Field out.
type Convert func(value any) any

// Field picks one stored value into one result Field.
type Field struct {
	Name, Path string
	Convert    Convert
}

// PickInto sets each Field found in rec on out, converted. Missing values
// and values the conversion rejects are left out.
func PickInto(out map[string]any, rec Record, fields []Field) map[string]any {
	for _, picked := range fields {
		if value := picked.Convert(rec.At(picked.Path)); value != nil {
			out[picked.Name] = value
		}
	}
	return out
}

// Numeric applies change to a number and rejects anything else.
func Numeric(change func(float64) any) Convert {
	return func(value any) any {
		number, ok := value.(float64)
		if !ok {
			return nil
		}
		return change(number)
	}
}

// Conversions used in the Field tables.
var (
	AsNumber    = Numeric(func(number float64) any { return formatters.Round2(number) })
	AsClock     = Numeric(func(seconds float64) any { return formatters.Clock(seconds) })
	AsPace      = Numeric(formatters.Pace)
	AsKm        = Numeric(func(metres float64) any { return formatters.Kilometres(metres) })
	AsMetresCm  = Numeric(func(centimetres float64) any { return formatters.Round2(centimetres / formatters.CmPerMetre) })
	AsKgGrams   = Numeric(func(grams float64) any { return formatters.Round2(grams / formatters.GramsPerKg) })
	AsClockMs   = Numeric(func(ms float64) any { return formatters.Clock(ms / formatters.MsPerSecond) })
	AsPercent   = Numeric(func(fraction float64) any { return math.Round(fraction * formatters.Percent) })
	AsTextValue = func(value any) any {
		if text, ok := value.(string); ok && text != "" {
			return text
		}
		return nil
	}
)

// Cleaner walks a decoded Record and keeps what may go to the model.
type Cleaner struct {
	// Drop says a key and its value never go out.
	Drop func(key string) bool
	// DropLists leaves out every list except the keys in KeepLists.
	DropLists bool
	// KeepLists are the list keys kept even when dropLists is set.
	KeepLists map[string]bool
	// Rename, when set, maps a kept key and value to the sent ones. final
	// means the value is already in its sent form and isn't walked again.
	Rename func(key string, value any) (name string, sent any, final bool)
}

// Clean returns value without dropped keys, nulls, empty lists and empty
// objects, floats rounded to two decimals; nil when nothing is left.
func (walk Cleaner) Clean(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return walk.cleanObject(typed)
	case []any:
		if walk.DropLists {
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
func (walk Cleaner) cleanObject(object map[string]any) any {
	out := make(map[string]any, len(object))
	for key, child := range object {
		if walk.Drop(key) {
			continue
		}
		name, sent, final := key, child, false
		if walk.Rename != nil {
			name, sent, final = walk.Rename(key, child)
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

// cleanChild cleans a kept key's value. With DropLists set, only a list named
// in KeepLists survives; every other list is left out.
func (walk Cleaner) cleanChild(key string, value any) any {
	if list, ok := value.([]any); walk.DropLists && ok {
		if !walk.KeepLists[key] {
			return nil
		}
		return walk.cleanList(list)
	}
	return walk.Clean(value)
}

// cleanList cleans each item of a list, dropping empty ones.
func (walk Cleaner) cleanList(list []any) any {
	kept := make([]any, 0, len(list))
	for _, item := range list {
		if cleaned := walk.Clean(item); cleaned != nil {
			kept = append(kept, cleaned)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

// IsPrivate reports a key holding the owner's name or a GPS position. These
// never go to the model, at any depth, shallow or full.
func IsPrivate(key string) bool {
	lower := strings.ToLower(key)
	return strings.HasPrefix(lower, "owner") || strings.HasSuffix(lower, "latitude") ||
		strings.HasSuffix(lower, "longitude")
}

// SnakeCase converts a camelCase key to snake_case: averageHR →
// average_hr, hrTimeInZone_1 → hr_time_in_zone_1.
func SnakeCase(key string) string {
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
