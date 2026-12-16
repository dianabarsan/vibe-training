package chats_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

func TestDefinitions(t *testing.T) {
	tools, _ := newTools(t)

	definitions := tools.Definitions()

	var names []string
	for _, definition := range definitions {
		names = append(names, definition.Name)
		var schema map[string]any
		if err := json.Unmarshal(definition.Parameters, &schema); err != nil || schema["type"] != "object" {
			t.Errorf("%s parameters %s: not an object schema (%v)", definition.Name, definition.Parameters, err)
		}
		if definition.Description == "" {
			t.Errorf("%s has no description", definition.Name)
		}
	}
	want := []string{"list_activities", "get_activity", "get_sleep", "get_daily", "get_hrv", "get_vo2max", "remember", "forget", "get_about_me_history", "get_chat", "search_past"}
	if !slices.Equal(names, want) {
		t.Errorf("names = %v, want %v", names, want)
	}
	for index, part := range map[int]string{
		2: "at most 366 days, counting both ends",
		1: "(vertical speed stays in m/s)",
	} {
		if !strings.Contains(definitions[index].Description, part) {
			t.Errorf("%s description lacks %q:\n%s", definitions[index].Name, part, definitions[index].Description)
		}
	}
}

func TestTypeListCountsStoredTypes(t *testing.T) {
	_, database := newTools(t)
	storeTypes(t, database)

	list, err := chats.TypeList(t.Context(), database)
	if err != nil {
		t.Fatalf("TypeList: %v", err)
	}

	for _, part := range []string{"mobility (1)", "running (1; 2 incl. children)", "trail_running (1)", "strength_training (1)"} {
		if !strings.Contains(list, part) {
			t.Errorf("type list lacks %q:\n%s", part, list)
		}
	}
}

func TestTypeListStoreFailure(t *testing.T) {
	_, database := newTools(t)
	if err := database.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	if _, err := chats.TypeList(t.Context(), database); err == nil {
		t.Error("TypeList on a closed database: no error")
	}
}

func TestToolResultCut(t *testing.T) {
	tools, database := newTools(t)
	longName := strings.Repeat("long run name ", 10)
	const stored = 150
	for index := range stored {
		addActivity(
			t,
			database,
			garminsync.Activity{
				ID:         int64(index + 1),
				StartLocal: at("2026-06-01", "08:00:00").AddDate(0, 0, index),
				TypeKey:    "running",
				TypeID:     1,
				Name:       longName,
			},
			fmt.Sprintf(
				`{
  "activityName": %q,
  "distance": 5000,
  "duration": 1500,
  "averageSpeed": 3.3
}`,
				longName,
			),
		)
	}
	result := tools.Run(t.Context(), 0, "list_activities", `{"from": "2026-01-01", "to": "2026-12-31"}`)
	if result.ErrCode != "truncated" || len(result.Content) > 20000 || result.ErrMessage == "" {
		t.Fatalf(
			"code %q, message %q, %d chars; want truncated within 20000",
			result.ErrCode,
			result.ErrMessage,
			len(result.Content),
		)
	}
	body := decode(t, result.Content)
	if body["note"] != "result cut; narrow the range" {
		t.Errorf("note = %v", body["note"])
	}
	activities := items(t, body, "activities")
	if len(activities) == 0 || len(activities) >= stored {
		t.Fatalf("kept %d of %d activities", len(activities), stored)
	}
	if last := activities[len(activities)-1]["id"]; last != float64(stored) {
		t.Errorf("last kept id = %v, want the newest (%d)", last, stored)
	}
	if room := 20000 - len(result.Content); room > 300 {
		t.Errorf("cut leaves %d chars unused; another item would fit", room)
	}
}

func TestToolActivityTooLong(t *testing.T) {
	tools, database := newTools(t)
	place := strings.Repeat("far away ", 2500)
	addActivity(
		t,
		database,
		garminsync.Activity{ID: 501, StartLocal: at("2026-12-01", "08:00:00"), TypeKey: "yoga", TypeID: 43},
		fmt.Sprintf(
			`{
  "activityId": 501,
  "locationName": %q
}`,
			place,
		),
	)
	runFailing(t, tools, "get_activity", `{"id": 501}`, "truncated")
	result := tools.Run(t.Context(), 0, "get_activity", `{"id": 501}`)
	if body := decode(t, result.Content); body["note"] != "result cut; narrow the range" {
		t.Errorf("note = %v, want the cut note", body["note"])
	}
	list := tools.Run(t.Context(), 0, "list_activities", `{"from": "2026-12-01", "to": "2026-12-01"}`)
	body := decode(t, list.Content)
	if list.ErrCode != "truncated" || len(items(t, body, "activities")) != 0 || len(list.Content) > 20000 {
		t.Errorf("list of one oversized item: code %q, %s; want truncated, empty list", list.ErrCode, list.Content)
	}
	if body["note"] != "result cut; narrow the range" {
		t.Errorf("list note = %v, want the cut note", body["note"])
	}
}

func TestToolUnknownName(t *testing.T) {
	tools, _ := newTools(t)
	runFailing(t, tools, "get_weather", `{}`, "unknown_tool")
}

func TestToolStoreFailure(t *testing.T) {
	tools, database := newTools(t)
	if err := database.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	for _, call := range []struct{ name, arguments string }{
		{"list_activities", `{"from": "2026-12-01", "to": "2026-12-02"}`},
		{"get_activity", `{"id": 1}`},
		{"get_vo2max", `{"from": "2026-12-01", "to": "2026-12-02"}`},
	} {
		result := tools.Run(t.Context(), 0, call.name, call.arguments)
		if result.ErrCode != "read_failed" || !strings.Contains(result.ErrMessage, "closed") {
			t.Errorf("%s: code %q, message %q; want read_failed with the cause", call.name, result.ErrCode, result.ErrMessage)
		}
		if result.Content != `{"error":"reading the stored data failed"}` {
			t.Errorf("%s: content %s; want the cause kept from the model", call.name, result.Content)
		}
	}
}

func TestInitRegistersChatTools(t *testing.T) {
	_, database := newTools(t)

	tools := llmtools.Build(llmtools.Env{DB: database, Config: config.Config{Location: testZone}, Now: time.Now}, nil, nil)

	var names []string
	for _, tool := range tools {
		names = append(names, tool.Spec.Name)
	}
	if !slices.Contains(names, "list_activities") || !slices.Contains(names, "search_past") {
		t.Errorf("built tools = %v, want chat's tools registered in init", names)
	}
}
