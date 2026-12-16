package garminsync_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

func TestToolMissingFieldsOmitted(t *testing.T) {
	tools, database := newTools(t)
	addActivity(
		t,
		database,
		garminsync.Activity{
			ID:         401,
			StartLocal: at("2015-03-01", "10:00:00"),
			TypeKey:    "running",
			TypeID:     1,
			Name:       "Old run",
		},
		bareRunJSON,
	)
	addHealth(t, database, "sleep", "2015-03-01", emptySleepJSON)
	activityKeys := []string{"id", "start", "type", "name"}
	for _, call := range []struct {
		name, arguments, list string
		keys                  []string
	}{
		{"list_activities", `{"from": "2015-03-01", "to": "2015-03-01"}`, "activities", activityKeys},
		{"get_activity", `{"id": 401, "full": true}`, "", activityKeys},
		{"get_sleep", `{"from": "2015-03-01", "to": "2015-03-01"}`, "nights", []string{"date"}},
		{
			"get_sleep",
			`{"from": "2015-03-01", "to": "2015-03-01", "full": true}`,
			"nights",
			[]string{"date", "deviceRemCapable"},
		},
	} {
		result := tools.Run(t, call.name, call.arguments)
		if strings.Contains(result.Content, "null") || result.ErrCode != "" {
			t.Errorf("%s(%s) = %s %s", call.name, call.arguments, result.ErrCode, result.Content)
		}
		body := decode(t, result.Content)
		if call.list == "" {
			wantKeys(t, activityOf(t, body), call.keys...)
		} else {
			wantKeys(t, items(t, body, call.list)[0], call.keys...)
		}
	}
}

func TestToolBadRange(t *testing.T) {
	tools, _ := newTools(t)
	for name, arguments := range map[string]string{
		"from after to":       `{"from": "2026-12-05", "to": "2026-12-04"}`,
		"367 days":            `{"from": "2024-01-01", "to": "2025-01-01"}`,
		"not a calendar date": `{"from": "2026-13-01", "to": "2026-12-04"}`,
		"not a date":          `{"from": "2026-12-01", "to": "yesterday"}`,
	} {
		t.Run(name, func(t *testing.T) {
			for _, tool := range []string{"list_activities", "get_sleep", "get_daily", "get_hrv", "get_vo2max"} {
				runFailing(t, tools, tool, arguments, "bad_range")
			}
		})
	}
	runTool(t, tools, "get_sleep", `{"from": "2024-01-01", "to": "2024-12-31"}`)
}

func TestToolUnknownID(t *testing.T) {
	tools, _ := newTools(t)
	runFailing(t, tools, "get_activity", `{"id": 999}`, "not_found")
}

func TestToolBadArguments(t *testing.T) {
	tools, _ := newTools(t)
	for _, call := range []struct{ name, arguments string }{
		{"list_activities", `{"from": "2026-12-01"`},
		{"list_activities", `{"from": "2026-12-01"}`},
		{"get_sleep", ``},
		{
			"get_daily",
			`{
  "from": "2026-12-01",
  "to": "2026-12-02",
  "days": 3
}`,
		},
		{"get_activity", `{"id": "101"}`},
		{"get_activity", `{}`},
		{"get_hrv", `[]`},
		{"get_vo2max", `{"from": "2026-12-01", "to": "2026-12-02"} {}`},
	} {
		runFailing(t, tools, call.name, call.arguments, "bad_arguments")
	}
}

func TestInitRegistersGarminTools(t *testing.T) {
	env := llmtools.Env{DB: openStore(t), Config: config.Config{Location: time.UTC}, Now: time.Now}
	var names []string
	for _, tool := range llmtools.Build(env, nil, nil) {
		names = append(names, tool.Spec.Name)
	}
	want := []string{"list_activities", "get_activity", "get_sleep", "get_daily", "get_hrv", "get_vo2max"}
	if !slices.Equal(names, want) {
		t.Errorf("registered tools = %v, want %v", names, want)
	}
}

func TestToolGetActivityDefinition(t *testing.T) {
	tools, _ := newTools(t)
	if description := tools["get_activity"].Spec.Description; !strings.Contains(description, "(vertical speed stays in m/s)") {
		t.Errorf("get_activity description lacks the vertical speed note:\n%s", description)
	}
}

func TestToolGetSleepDefinition(t *testing.T) {
	tools, _ := newTools(t)
	if description := tools["get_sleep"].Spec.Description; !strings.Contains(description, "at most 366 days, counting both ends") {
		t.Errorf("get_sleep description lacks the range limit:\n%s", description)
	}
}
