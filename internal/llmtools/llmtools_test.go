package llmtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/garminconnector"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
)

// withRegistry runs the test on an empty registry and puts the real one back
// after, so tests don't see the builders features register in init.
func withRegistry(t *testing.T) {
	t.Helper()
	saved := builders
	builders = nil
	t.Cleanup(func() { builders = saved })
}

func namedTool(name string) Tool {
	return Tool{
		Spec: llmconnector.Tool{Name: name},
		Run:  func(context.Context, int64, string) (any, error) { return name, nil },
	}
}

// seen is what one builder was called with.
type seen struct {
	env    Env
	model  llmconnector.Model
	garmin garminconnector.Garmin
}

func TestBuildRunsEveryRegisteredBuilder(t *testing.T) {
	withRegistry(t)
	var calls []seen
	Register(func(env Env, model llmconnector.Model, garmin garminconnector.Garmin) []Tool {
		calls = append(calls, seen{env, model, garmin})
		return []Tool{namedTool("first_a"), namedTool("first_b")}
	})
	Register(func(env Env, model llmconnector.Model, garmin garminconnector.Garmin) []Tool {
		calls = append(calls, seen{env, model, garmin})
		return []Tool{namedTool("second")}
	})
	moment := time.Date(2026, time.December, 14, 9, 0, 0, 0, time.UTC)
	env := Env{Now: func() time.Time { return moment }}
	model := &llmconnector.Client{}

	tools := Build(env, model, nil)

	var names []string
	for _, tool := range tools {
		names = append(names, tool.Spec.Name)
	}
	if want := []string{"first_a", "first_b", "second"}; len(names) != len(want) || names[0] != want[0] || names[1] != want[1] || names[2] != want[2] {
		t.Errorf("tools = %v, want %v", names, want)
	}
	if len(calls) != 2 {
		t.Fatalf("builders called %d times, want 2", len(calls))
	}
	for index, call := range calls {
		if call.env.Now() != moment || call.model != model || call.garmin != nil {
			t.Errorf("builder %d got %+v, want the env, model and garmin given to Build", index, call)
		}
	}
}

func TestBuildWithNothingRegistered(t *testing.T) {
	withRegistry(t)

	if tools := Build(Env{}, nil, nil); len(tools) != 0 {
		t.Errorf("tools = %v, want none", tools)
	}
}

func TestFailedCarriesCodeAndMessage(t *testing.T) {
	err := Failed(CodeBadRange, "from %s is after to", "2026-12-14")

	failure, ok := errors.AsType[*Error](err)
	if !ok {
		t.Fatalf("Failed returned %T, want *Error", err)
	}
	if failure.Code != CodeBadRange || failure.Error() != "from 2026-12-14 is after to" {
		t.Errorf("failure = %+v", failure)
	}
}

func TestFromSpecsKeepsOrderTextAndRun(t *testing.T) {
	tools := FromSpecs(
		ToolSpec{
			Name:        "first",
			Description: "The first tool.",
			Parameters:  `{"type":"object"}`,
			Run: func(context.Context, int64, string) (any, error) {
				return "ran first", nil
			},
		},
		ToolSpec{
			Name:        "second",
			Description: "The second tool.",
			Parameters:  `{"type":"object","properties":{}}`,
			Run: func(_ context.Context, chatID int64, arguments string) (any, error) {
				return fmt.Sprintf("chat %d got %s", chatID, arguments), nil
			},
		},
	)

	if len(tools) != 2 {
		t.Fatalf("got %d tools, want 2", len(tools))
	}
	want := []llmconnector.Tool{
		{Name: "first", Description: "The first tool.", Parameters: json.RawMessage(`{"type":"object"}`)},
		{Name: "second", Description: "The second tool.", Parameters: json.RawMessage(`{"type":"object","properties":{}}`)},
	}
	for index, tool := range tools {
		if tool.Spec.Name != want[index].Name || tool.Spec.Description != want[index].Description ||
			string(tool.Spec.Parameters) != string(want[index].Parameters) {
			t.Errorf("tool %d spec = %+v, want %+v", index, tool.Spec, want[index])
		}
	}
	if got, err := tools[0].Run(t.Context(), 1, "{}"); err != nil || got != "ran first" {
		t.Errorf("first Run = %v, %v; want ran first", got, err)
	}
	if got, err := tools[1].Run(t.Context(), 7, `{"x":1}`); err != nil || got != `chat 7 got {"x":1}` {
		t.Errorf("second Run = %v, %v", got, err)
	}
}
