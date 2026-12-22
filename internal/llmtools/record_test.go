package llmtools

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestDecodeRecord(t *testing.T) {
	record, err := DecodeRecord(json.RawMessage(`{"a":{"b":1.5}}`))
	if err != nil {
		t.Fatalf("DecodeRecord: %v", err)
	}
	if got := record.At("a.b"); got != 1.5 {
		t.Errorf("At(a.b) = %v, want 1.5", got)
	}
	if _, err := DecodeRecord(json.RawMessage(`not json`)); err == nil || !strings.Contains(err.Error(), "stored JSON") {
		t.Errorf("bad JSON error = %v, want one naming stored JSON", err)
	}
}

func TestRecordAtMissingSteps(t *testing.T) {
	record := Record{"a": map[string]any{"b": "x"}, "list": []any{1.0}}
	for _, path := range []string{"missing", "a.missing", "a.b.c", "list.0"} {
		if got := record.At(path); got != nil {
			t.Errorf("At(%q) = %v, want nil", path, got)
		}
	}
}

func TestPickIntoConvertsAndSkips(t *testing.T) {
	record := Record{
		"distance": 10500.0,
		"time":     3725.0,
		"speed":    2.5,
		"name":     "Easy run",
		"empty":    "",
		"text":     "not a number",
		"fraction": 0.456,
		"grams":    72500.0,
		"cm":       180.0,
		"ms":       90000.0,
		"value":    3.14159,
	}
	fields := []Field{
		{"distance_km", "distance", AsKm},
		{"duration", "time", AsClock},
		{"pace", "speed", AsPace},
		{"name", "name", AsTextValue},
		{"blank", "empty", AsTextValue},
		{"number_from_text", "text", AsNumber},
		{"missing", "nowhere", AsNumber},
		{"percent", "fraction", AsPercent},
		{"weight_kg", "grams", AsKgGrams},
		{"height_m", "cm", AsMetresCm},
		{"elapsed", "ms", AsClockMs},
		{"value", "value", AsNumber},
		{"not_text", "value", AsTextValue},
	}
	got := PickInto(map[string]any{"kept": true}, record, fields)
	want := map[string]any{
		"kept":        true,
		"distance_km": 10.5,
		"duration":    "1:02:05",
		"pace":        "6:40",
		"name":        "Easy run",
		"percent":     46.0,
		"weight_kg":   72.5,
		"height_m":    1.8,
		"elapsed":     "0:01:30",
		"value":       3.14,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("PickInto = %#v\nwant %#v", got, want)
	}
}

func TestCleanerCleans(t *testing.T) {
	walk := Cleaner{Drop: func(key string) bool { return key == "secret" || IsPrivate(key) }}
	value := map[string]any{
		"keep":           1.23456,
		"secret":         "x",
		"ownerFullName":  "Me",
		"startLatitude":  1.0,
		"endLongitude":   2.0,
		"nothing":        nil,
		"emptyList":      []any{},
		"emptyObject":    map[string]any{"secret": 1.0},
		"list":           []any{map[string]any{"secret": 1.0}, "kept", 2.004},
		"text":           "hi",
		"nestedNull":     map[string]any{"a": nil},
		"listOfEmpties":  []any{nil, map[string]any{}},
		"objectWithKeep": map[string]any{"keep": true},
	}
	want := map[string]any{
		"keep":           1.23,
		"list":           []any{"kept", 2.0},
		"text":           "hi",
		"objectWithKeep": map[string]any{"keep": true},
	}
	if got := walk.Clean(value); !reflect.DeepEqual(got, want) {
		t.Errorf("Clean = %#v\nwant %#v", got, want)
	}
	if got := walk.Clean(map[string]any{"secret": 1.0}); got != nil {
		t.Errorf("Clean of only dropped keys = %#v, want nil", got)
	}
}

func TestCleanerDropListsKeepsNamedLists(t *testing.T) {
	walk := Cleaner{
		Drop:      func(string) bool { return false },
		DropLists: true,
		KeepLists: map[string]bool{"levels": true},
	}
	value := map[string]any{"levels": []any{1.0}, "other": []any{2.0}, "n": 3.0}
	want := map[string]any{"levels": []any{1.0}, "n": 3.0}
	if got := walk.Clean(value); !reflect.DeepEqual(got, want) {
		t.Errorf("Clean = %#v\nwant %#v", got, want)
	}
	if got := walk.Clean([]any{1.0}); got != nil {
		t.Errorf("Clean of a top-level list with DropLists = %#v, want nil", got)
	}
}

func TestCleanerRenames(t *testing.T) {
	walk := Cleaner{
		Drop: func(string) bool { return false },
		Rename: func(key string, value any) (string, any, bool) {
			if key == "raw" {
				return "final", value, true
			}
			return SnakeCase(key), value, false
		},
	}
	value := map[string]any{"averageHR": 150.004, "raw": map[string]any{"x": nil}}
	want := map[string]any{"average_hr": 150.0, "final": map[string]any{"x": nil}}
	if got := walk.Clean(value); !reflect.DeepEqual(got, want) {
		t.Errorf("Clean = %#v\nwant %#v", got, want)
	}
}

func TestSnakeCase(t *testing.T) {
	tests := map[string]string{
		"averageHR":       "average_hr",
		"hrTimeInZone_1":  "hr_time_in_zone_1",
		"vO2MaxValue":     "v_o2_max_value",
		"HRVStatus":       "hrv_status",
		"distance":        "distance",
		"max20MinPower":   "max20_min_power",
		"startTimeGMT":    "start_time_gmt",
		"already_snaked":  "already_snaked",
		"ABC":             "abc",
		"elevationGainCm": "elevation_gain_cm",
	}
	for key, want := range tests {
		if got := SnakeCase(key); got != want {
			t.Errorf("SnakeCase(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestIsPrivate(t *testing.T) {
	for key, want := range map[string]bool{
		"ownerId":        true,
		"OwnerFullName":  true,
		"startLatitude":  true,
		"endLongitude":   true,
		"distance":       false,
		"latitudeOffset": false,
	} {
		if got := IsPrivate(key); got != want {
			t.Errorf("IsPrivate(%q) = %v, want %v", key, got, want)
		}
	}
}
