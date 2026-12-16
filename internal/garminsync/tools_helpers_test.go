package garminsync_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

// ownerValues are the person-name values in the fixtures; none may reach the model.
var ownerValues = []string{"Ana Runner", "ana_runner", "profile.png"}

// toolResult is one tool call as the model would see it, before the chat
// runner's size cut: the JSON body, or the error code and message.
type toolResult struct {
	Content    string
	ErrCode    string
	ErrMessage string
}

// testTools runs garminsync's tools by name.
type testTools map[string]llmtools.Tool

// newTools opens an empty database and returns garminsync's tools over it, in
// testZone.
func newTools(t *testing.T) (testTools, *db.DB) {
	t.Helper()
	database := openStore(t)
	env := llmtools.Env{DB: database, Config: config.Config{Location: testZone()}, Now: time.Now}
	tools := testTools{}
	for _, tool := range garminsync.BuildTools(env, nil, nil) {
		tools[tool.Spec.Name] = tool
	}
	return tools, database
}

// Run calls the tool name with arguments and encodes its body the way the
// chat runner does: a list as an object under its key.
func (tools testTools) Run(t *testing.T, name, arguments string) toolResult {
	t.Helper()
	tool, ok := tools[name]
	if !ok {
		t.Fatalf("no tool %q", name)
	}
	body, err := tool.Run(t.Context(), 0, arguments)
	if err != nil {
		code := "read_failed"
		if failure, ok := errors.AsType[*llmtools.Error](err); ok {
			code = failure.Code
		}
		content, _ := json.Marshal(map[string]string{"error": err.Error()})
		return toolResult{Content: string(content), ErrCode: code, ErrMessage: err.Error()}
	}
	if list, ok := body.(llmtools.List); ok {
		object := map[string]any{list.Key: list.Items}
		maps.Copy(object, list.Fields)
		body = object
	}
	content, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("%s body does not encode: %v", name, err)
	}
	return toolResult{Content: string(content)}
}

// runTool runs a tool that must succeed and decodes its result.
func runTool(t *testing.T, tools testTools, name, arguments string) map[string]any {
	t.Helper()
	result := tools.Run(t, name, arguments)
	if result.ErrCode != "" {
		t.Fatalf("%s(%s): %s: %s", name, arguments, result.ErrCode, result.ErrMessage)
	}
	return decode(t, result.Content)
}

// runFailing runs a tool that must fail with code.
func runFailing(t *testing.T, tools testTools, name, arguments, code string) {
	t.Helper()
	if result := tools.Run(t, name, arguments); result.ErrCode != code {
		t.Fatalf("%s(%s) code = %q, want %q (content %s)", name, arguments, result.ErrCode, code, result.Content)
	}
}

// at is a local time in testZone.
func at(day, clock string) time.Time {
	moment, err := time.ParseInLocation(time.DateTime, day+" "+clock, testZone())
	if err != nil {
		panic(err)
	}
	return moment
}

// addActivity stores an activity with the given ids, type, start and raw JSON.
func addActivity(t *testing.T, database *db.DB, activity garminsync.Activity, raw string) {
	t.Helper()
	activity.Day = activity.StartLocal.Format(time.DateOnly)
	activity.Raw = json.RawMessage(raw)
	if _, err := garminsync.UpsertActivity(t.Context(), database, activity); err != nil {
		t.Fatalf("UpsertActivity %d: %v", activity.ID, err)
	}
}

// addHealth stores one health day of kind.
func addHealth(t *testing.T, database *db.DB, kind, day, raw string) {
	t.Helper()
	if err := garminsync.UpsertHealthDay(t.Context(), database, kind, day, json.RawMessage(raw)); err != nil {
		t.Fatalf("UpsertHealthDay %s %s: %v", kind, day, err)
	}
}

func decode(t *testing.T, content string) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(content), &body); err != nil {
		t.Fatalf("result is not a JSON object: %v\n%s", err, content)
	}
	return body
}

// items returns the list under key in a decoded result.
func items(t *testing.T, body map[string]any, key string) []map[string]any {
	t.Helper()
	list, ok := body[key].([]any)
	if !ok {
		t.Fatalf("result has no list %q: %v", key, body)
	}
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		out = append(out, item.(map[string]any))
	}
	return out
}

// activityOf returns the activity object of a get_activity result.
func activityOf(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	found, ok := body["activity"].(map[string]any)
	if !ok {
		t.Fatalf("result has no activity object: %v", body)
	}
	return found
}

// wantKeys checks that item has exactly the keys in want.
func wantKeys(t *testing.T, item map[string]any, want ...string) {
	t.Helper()
	got := slices.Sorted(maps.Keys(item))
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("keys = %v\nwant %v", got, want)
	}
}

// wantValues checks the listed values in item, compared as JSON.
func wantValues(t *testing.T, item map[string]any, want map[string]any) {
	t.Helper()
	for key, value := range want {
		got, _ := json.Marshal(item[key])
		expected, _ := json.Marshal(value)
		if string(got) != string(expected) {
			t.Errorf("%s = %s, want %s", key, got, expected)
		}
	}
}

// wantNoPrivateData checks that content holds no owner name and no GPS.
func wantNoPrivateData(t *testing.T, content string) {
	t.Helper()
	lower := strings.ToLower(content)
	for _, banned := range append(slices.Clone(ownerValues), "owner", "latitude", "longitude", gpsLatitude, gpsLongitude) {
		if strings.Contains(lower, strings.ToLower(banned)) {
			t.Errorf("result contains %q:\n%s", banned, content)
		}
	}
}

// wantDefinition checks that spec, a tool as the model sees it, has exactly
// description and parameters; the parameters are compared as JSON, so
// spacing does not count.
func wantDefinition(t *testing.T, spec llmconnector.Tool, description, parameters string) {
	t.Helper()
	if spec.Description != description {
		t.Errorf("%s description = %q\nwant %q", spec.Name, spec.Description, description)
	}
	var got, want bytes.Buffer
	if err := json.Compact(&got, spec.Parameters); err != nil {
		t.Fatalf("%s parameters are not JSON: %v", spec.Name, err)
	}
	if err := json.Compact(&want, []byte(parameters)); err != nil {
		t.Fatalf("want parameters are not JSON: %v", err)
	}
	if got.String() != want.String() {
		t.Errorf("%s parameters = %s\nwant %s", spec.Name, got.String(), want.String())
	}
}
