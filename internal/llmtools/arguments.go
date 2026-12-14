package llmtools

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

// MaxRangeDays caps a from-to range, both days counted.
const MaxRangeDays = 366

// DateRule is the part of every ranged tool's description about dates.
const DateRule = "`from` and `to` are local dates YYYY-MM-DD, both required and inclusive, at most 366 days, counting both ends."

// List is a tool body holding one named list of items. The chat runner cuts
// it to the newest items that fit when it is too big for the model.
type List struct {
	Key   string
	Items []map[string]any
	// CutHint ends the cut texts; "" means the ranged tools' "narrow the range".
	CutHint string
	// Fields are the body's other top-level fields, kept whole when the list is cut.
	Fields map[string]any
}

// DecodeArguments decodes the model's JSON arguments into target, refusing
// unknown fields and anything after the object.
func DecodeArguments(arguments string, target any) error {
	decoder := json.NewDecoder(strings.NewReader(arguments))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return Failed(CodeBadArguments, "arguments are not the expected JSON object: %v", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Failed(CodeBadArguments, "arguments have extra content after the JSON object")
	}
	return nil
}

// DayRange is a checked from-to range of local dates, both inclusive.
type DayRange struct {
	From, To string
}

// CheckRange checks a from-to range: both present, real dates, from <= to,
// at most MaxRangeDays days counting both ends.
func CheckRange(from, to string) (DayRange, error) {
	if from == "" || to == "" {
		return DayRange{}, Failed(CodeBadArguments, "from and to are both required (YYYY-MM-DD)")
	}
	first, err := time.Parse(time.DateOnly, from)
	if err != nil {
		return DayRange{}, Failed(CodeBadRange, "from %q is not a date in YYYY-MM-DD form", from)
	}
	last, err := time.Parse(time.DateOnly, to)
	if err != nil {
		return DayRange{}, Failed(CodeBadRange, "to %q is not a date in YYYY-MM-DD form", to)
	}
	if last.Before(first) {
		return DayRange{}, Failed(CodeBadRange, "from %s is after to %s", from, to)
	}
	if days := int(last.Sub(first).Hours()/24) + 1; days > MaxRangeDays {
		return DayRange{}, Failed(CodeBadRange, "the range is %d days; at most %d", days, MaxRangeDays)
	}
	return DayRange{From: from, To: to}, nil
}
