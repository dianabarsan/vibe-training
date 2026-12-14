package memories

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

// ToolResult is what remember and forget return: the body for the model and
// the change to save. Chat saves the change in the transaction of the tool
// row, so the entry keeps the row's id (refactor plan question P2).
type ToolResult struct {
	Body   any
	Change Change
}

func init() {
	llmtools.Register(buildTools)
}

// memoryTools reads and changes the memory for the model. location and now
// give the default date of a new entry.
type memoryTools struct {
	database *db.DB
	location *time.Location
	now      func() time.Time
}

// toolSpec is one tool as the model sees it, with its handler.
type toolSpec struct {
	name, description, parameters string
	run                           func(tools *memoryTools, ctx context.Context, chatID int64, arguments string) (any, error)
}

// buildTools is the memory feature's tool builder, in the order the model
// sees them after the data tools (plan decision 36).
func buildTools(env llmtools.Env, _ llmconnector.Model, _ garminconnector.Garmin) []llmtools.Tool {
	tools := &memoryTools{database: env.DB, location: env.Config.Location, now: env.Now}
	list := make([]llmtools.Tool, 0, len(memorySpecs))
	for _, spec := range memorySpecs {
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

// memorySpecs are the memory tools.
var memorySpecs = [3]toolSpec{
	{
		name: "remember",
		description: "Saves an entry to memory; an existing entry with the same key is replaced. " +
			"Returns the saved key and the replaced text, if any.",
		parameters: `{
  "type": "object",
  "properties": {
    "kind": {
      "type": "string",
      "enum": [
        "fact",
        "coach_note"
      ],
      "description": "fact (about me) or coach_note (your judgment)"
    },
    "key": {
      "type": "string",
      "description": "topic key: lowercase letters, digits and _, starting with a letter, max 40 characters"
    },
    "text": {
      "type": "string",
      "description": "the entry, max 300 characters"
    },
    "reason": {
      "type": "string",
      "description": "why; required for coach_note"
    },
    "date": {
      "type": "string",
      "description": "when it became true, local YYYY-MM-DD HH:MM:SS or YYYY-MM-DD; default now"
    },
    "approx": {
      "type": "boolean",
      "description": "true when you worked the date out; only with date"
    }
  },
  "required": [
    "kind",
    "key",
    "text"
  ]
}`,
		run: (*memoryTools).remember,
	},
	{
		name: "forget",
		description: "Removes a chat entry from memory. Entries from my about-me block can't be removed. " +
			"Returns the removed text.",
		parameters: `{
  "type": "object",
  "properties": {
    "key": {
      "type": "string",
      "description": "key of the entry to remove"
    },
    "reason": {
      "type": "string",
      "description": "why the entry is no longer true"
    }
  },
  "required": [
    "key",
    "reason"
  ]
}`,
		run: (*memoryTools).forget,
	},
	{
		name: "get_about_me_history",
		description: "Returns every version of my about-me block, oldest first, each with the local date it was saved " +
			"(YYYY-MM-DD HH:MM:SS). The last one is current.",
		parameters: `{
  "type": "object",
  "properties": {}
}`,
		run: (*memoryTools).getAboutMeHistory,
	},
}

// rememberArguments are remember's arguments.
type rememberArguments struct {
	Kind   string `json:"kind"`
	Key    string `json:"key"`
	Text   string `json:"text"`
	Reason string `json:"reason"`
	Date   string `json:"date"`
	Approx bool   `json:"approx"`
}

// remember saves a chat entry. Its result names the text it replaced.
func (tools *memoryTools) remember(ctx context.Context, _ int64, arguments string) (any, error) {
	var parsed rememberArguments
	if err := llmtools.DecodeArguments(arguments, &parsed); err != nil {
		return nil, err
	}
	if parsed.Kind != KindFact && parsed.Kind != KindCoachNote {
		return nil, llmtools.Failed(llmtools.CodeBadArguments, "kind must be fact or coach_note")
	}
	reason, err := CheckReason(parsed.Reason)
	if err != nil {
		return nil, llmtools.Failed(llmtools.CodeBadArguments, "%v", err)
	}
	parsed.Reason = reason
	if parsed.Kind == KindCoachNote && parsed.Reason == "" {
		return nil, llmtools.Failed(llmtools.CodeBadArguments, "a coach_note needs a reason")
	}
	parsed.Text = OneLine(parsed.Text)
	date, err := CheckEntry(parsed.Key, parsed.Text, parsed.Date, parsed.Approx)
	if err != nil {
		return nil, llmtools.Failed(llmtools.CodeBadArguments, "%v", err)
	}
	if date == "" {
		date = tools.now().In(tools.location).Format(time.DateTime)
	}
	existing, err := tools.chatEntry(ctx, parsed.Key)
	if err != nil {
		return nil, err
	}
	body := map[string]string{"saved": parsed.Key}
	if existing != nil {
		body["replaced"] = existing.Text
	}
	entry := Memory{
		Key:    parsed.Key,
		Kind:   parsed.Kind,
		Source: SourceChat,
		Text:   parsed.Text,
		Reason: parsed.Reason,
		Date:   date,
		Approx: parsed.Approx,
	}
	return ToolResult{
		Body:   body,
		Change: Change{Remember: &entry, Reason: parsed.Reason},
	}, nil
}

// forgetArguments are forget's arguments.
type forgetArguments struct {
	Key    string `json:"key"`
	Reason string `json:"reason"`
}

// forget removes a chat entry. A block entry can't be removed by the model.
func (tools *memoryTools) forget(ctx context.Context, _ int64, arguments string) (any, error) {
	var parsed forgetArguments
	if err := llmtools.DecodeArguments(arguments, &parsed); err != nil {
		return nil, err
	}
	if strings.TrimSpace(parsed.Reason) == "" {
		return nil, llmtools.Failed(llmtools.CodeBadArguments, "reason is required")
	}
	entries, err := Memories(ctx, tools.database)
	if err != nil {
		return nil, err
	}
	var inBlock bool
	for _, entry := range entries {
		if entry.Key != parsed.Key {
			continue
		}
		if entry.Source == SourceChat {
			return ToolResult{
				Body:   map[string]string{"removed": entry.Text},
				Change: Change{Forget: parsed.Key, Reason: parsed.Reason},
			}, nil
		}
		inBlock = true
	}
	if inBlock {
		return nil, llmtools.Failed(llmtools.CodeNotFound, "%s is from your about-me block; only you can change it", parsed.Key)
	}
	return nil, llmtools.Failed(llmtools.CodeNotFound, "no memory entry %s", parsed.Key)
}

// chatEntry returns the chat entry with key, or nil.
func (tools *memoryTools) chatEntry(ctx context.Context, key string) (*Memory, error) {
	entries, err := Memories(ctx, tools.database)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.Source == SourceChat && entry.Key == key {
			return &entry, nil
		}
	}
	return nil, nil
}

// getAboutMeHistory returns every about-me version, oldest first.
func (tools *memoryTools) getAboutMeHistory(ctx context.Context, _ int64, arguments string) (any, error) {
	var parsed struct{}
	if err := llmtools.DecodeArguments(arguments, &parsed); err != nil {
		return nil, err
	}
	versions, err := AboutMeVersions(ctx, tools.database)
	if err != nil {
		return nil, err
	}
	list := llmtools.List{
		Key:     "versions",
		Items:   make([]map[string]any, 0, len(versions)),
		CutHint: "older versions left out",
	}
	for _, version := range versions {
		list.Items = append(list.Items, map[string]any{
			"date": version.CreatedAt.In(tools.location).Format(time.DateTime),
			"text": version.Text,
		})
	}
	return list, nil
}
