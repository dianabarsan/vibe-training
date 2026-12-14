package chat

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
	"github.com/dianabarsan/vibe-training/internal/memory"
)

// memoryResult is what a memory tool's handler returns: the body for the
// model and the change to save with the tool row.
type memoryResult struct {
	body   any
	change db.MemoryChange
}

// memorySpecs are the memory tools, in the order the model sees them after
// the data tools (plan decision 36).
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
		run: (*Tools).remember,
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
		run: (*Tools).forget,
	},
	{
		name: "get_about_me_history",
		description: "Returns every version of my about-me block, oldest first, each with the local date it was saved " +
			"(YYYY-MM-DD HH:MM:SS). The last one is current.",
		parameters: `{
  "type": "object",
  "properties": {}
}`,
		run: (*Tools).getAboutMeHistory,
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
func (tools *Tools) remember(ctx context.Context, _ int64, arguments string) (any, error) {
	var parsed rememberArguments
	if err := llmtools.DecodeArguments(arguments, &parsed); err != nil {
		return nil, err
	}
	if parsed.Kind != db.KindFact && parsed.Kind != db.KindCoachNote {
		return nil, llmtools.Failed(llmtools.CodeBadArguments, "kind must be fact or coach_note")
	}
	reason, err := memory.CheckReason(parsed.Reason)
	if err != nil {
		return nil, llmtools.Failed(llmtools.CodeBadArguments, "%v", err)
	}
	parsed.Reason = reason
	if parsed.Kind == db.KindCoachNote && parsed.Reason == "" {
		return nil, llmtools.Failed(llmtools.CodeBadArguments, "a coach_note needs a reason")
	}
	parsed.Text = memory.OneLine(parsed.Text)
	date, err := memory.CheckEntry(parsed.Key, parsed.Text, parsed.Date, parsed.Approx)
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
	entry := db.Memory{
		Key:    parsed.Key,
		Kind:   parsed.Kind,
		Source: db.SourceChat,
		Text:   parsed.Text,
		Reason: parsed.Reason,
		Date:   date,
		Approx: parsed.Approx,
	}
	return memoryResult{
		body:   body,
		change: db.MemoryChange{Remember: &entry, Reason: parsed.Reason},
	}, nil
}

// forgetArguments are forget's arguments.
type forgetArguments struct {
	Key    string `json:"key"`
	Reason string `json:"reason"`
}

// forget removes a chat entry. A block entry can't be removed by the model.
func (tools *Tools) forget(ctx context.Context, _ int64, arguments string) (any, error) {
	var parsed forgetArguments
	if err := llmtools.DecodeArguments(arguments, &parsed); err != nil {
		return nil, err
	}
	if strings.TrimSpace(parsed.Reason) == "" {
		return nil, llmtools.Failed(llmtools.CodeBadArguments, "reason is required")
	}
	entries, err := tools.database.Memories(ctx)
	if err != nil {
		return nil, err
	}
	var inBlock bool
	for _, entry := range entries {
		if entry.Key != parsed.Key {
			continue
		}
		if entry.Source == db.SourceChat {
			return memoryResult{
				body:   map[string]string{"removed": entry.Text},
				change: db.MemoryChange{Forget: parsed.Key, Reason: parsed.Reason},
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
func (tools *Tools) chatEntry(ctx context.Context, key string) (*db.Memory, error) {
	entries, err := tools.database.Memories(ctx)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.Source == db.SourceChat && entry.Key == key {
			return &entry, nil
		}
	}
	return nil, nil
}

// getAboutMeHistory returns every about-me version, oldest first.
func (tools *Tools) getAboutMeHistory(ctx context.Context, _ int64, arguments string) (any, error) {
	var parsed struct{}
	if err := llmtools.DecodeArguments(arguments, &parsed); err != nil {
		return nil, err
	}
	versions, err := tools.database.AboutMeVersions(ctx)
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

// memoryLines is the prompt's memory section (decisions 8-10 and N8), or ""
// when there are no entries. memories are sorted by source, then key.
func memoryLines(memories []db.Memory) string {
	var block, chats []string
	for _, entry := range memories {
		if entry.Source == db.SourceBlock {
			block = append(block, blockLine(entry))
		} else {
			chats = append(chats, chatLine(entry))
		}
	}
	var sections []string
	if len(block) > 0 {
		sections = append(sections, "About me (from my block):\n"+strings.Join(block, "\n"))
	}
	if len(chats) > 0 {
		sections = append(sections, "From chats:\n"+strings.Join(chats, "\n"))
	}
	if len(sections) == 0 {
		return ""
	}
	return "Memory:\n" + strings.Join(sections, "\n")
}

func blockLine(entry db.Memory) string {
	return fmt.Sprintf("- %s: %s%s", entry.Key, entry.Text, sinceSuffix(entry))
}

func chatLine(entry db.Memory) string {
	kind := "fact"
	if entry.Kind == db.KindCoachNote {
		kind = "coach note"
	}
	line := fmt.Sprintf("- %s (%s): %s", entry.Key, kind, entry.Text)
	if entry.Reason != "" {
		line += ". Reason: " + entry.Reason
	}
	return line + sinceSuffix(entry)
}

// sinceSuffix is " (since <date>[, approx])", or "" for an undated entry.
func sinceSuffix(entry db.Memory) string {
	if entry.Date == "" {
		return ""
	}
	if entry.Approx {
		return " (since " + entry.Date + ", approx)"
	}
	return " (since " + entry.Date + ")"
}
