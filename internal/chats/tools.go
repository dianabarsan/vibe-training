// Package chats answers questions about the owner's Garmin data with an LLM.
// This file holds the memory and search tools and the runner for every tool
// the model calls: argument checks are in llmtools, the result size cut here.
package chats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/formatters"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/history"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

const (
	// maxResultBytes caps the JSON text, in bytes, one tool result sends to the model.
	maxResultBytes = 20000
	// cutNote tells the model that a list was cut.
	cutNote = "result cut; narrow the range"
)

// ToolResult is one tool call's outcome. Content is the JSON text sent to the
// model; ErrCode is empty on success. A cut result carries both its data and
// ErrCode truncated.
type ToolResult struct {
	Content    string
	ErrCode    string
	ErrMessage string
	// Memory is the change a successful remember or forget makes; it is saved
	// in the same transaction as the tool row. nil for every other result.
	Memory *memories.Change
}

// Tools reads the owner's stored Garmin data and memory for the model.
type Tools struct {
	database *db.DB
	location *time.Location
	now      func() time.Time
	searcher Searcher
	cutoff   float64
}

// NewTools returns the tools over db. location is the owner's zone, used for
// times Garmin stores as epoch milliseconds and for dates shown to the model.
// now is the clock remember uses for an entry without a date. search_past
// embeds its query with searcher and keeps hits scoring above cutoff.
func NewTools(
	database *db.DB,
	location *time.Location,
	now func() time.Time,
	searcher Searcher,
	cutoff float64,
) *Tools {
	return &Tools{
		database: database,
		location: location,
		now:      now,
		searcher: searcher,
		cutoff:   cutoff,
	}
}

func init() {
	llmtools.Register(buildTools)
}

// buildTools is chat's tool builder: the data, memory and search tools over
// env's database. search_past embeds its query with model.
func buildTools(env llmtools.Env, model llmconnector.Model, _ garminconnector.Garmin) []llmtools.Tool {
	searcher := history.NewEmbedder(env.DB, model, env.Config.EmbeddingModel, env.Now)
	return NewTools(env.DB, env.Config.Location, env.Now, searcher, env.Config.SearchCutoff).List()
}

// List returns the tools for the model, in the order it sees them.
func (tools *Tools) List() []llmtools.Tool {
	list := make([]llmtools.Tool, 0, len(toolSpecs))
	for _, spec := range toolSpecs {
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

// handler runs one tool on its raw arguments and returns its result body.
// chatID is the chat the call belongs to.
type handler func(tools *Tools, ctx context.Context, chatID int64, arguments string) (any, error)

// toolSpec is one tool as the model sees it, with its handler.
type toolSpec struct {
	name, description, parameters string
	run                           handler
}

// toolSpecs lists the tools in the order the model sees them.
var toolSpecs = []toolSpec{
	searchSpecs[0],
	searchSpecs[1],
}

// Toolbox runs the tools chat is given, whichever feature they come from.
type Toolbox struct {
	tools []llmtools.Tool
}

// NewToolbox returns a toolbox over tools.
func NewToolbox(tools []llmtools.Tool) *Toolbox {
	return &Toolbox{tools: tools}
}

// Definitions returns what the model sees of every tool.
func (toolbox *Toolbox) Definitions() []llmconnector.Tool {
	definitions := make([]llmconnector.Tool, 0, len(toolbox.tools))
	for _, tool := range toolbox.tools {
		definitions = append(definitions, tool.Spec)
	}
	return definitions
}

// typeList returns the stored activity type keys with their counts
// ("running (12), strength_training (4)") for the system prompt.
func typeList(ctx context.Context, database *db.DB) (string, error) {
	types, err := garminsync.ActivityTypes(ctx, database)
	if err != nil {
		return "", fmt.Errorf("activity types: %w", err)
	}
	return strings.Join(typeCountLabels(types), ", "), nil
}

// typeCountLabels formats the stored type counts for the model. A parent key
// shows its own count and the total with its children, because the filter
// matches children too.
func typeCountLabels(types []garminsync.TypeCount) []string {
	totals := make(map[string]int, len(types))
	hasChildren := make(map[string]bool, len(types))
	for _, typeCount := range types {
		totals[typeCount.Key] += typeCount.Count
		if typeCount.ParentKey != "" && typeCount.ParentKey != typeCount.Key {
			totals[typeCount.ParentKey] += typeCount.Count
			hasChildren[typeCount.ParentKey] = true
		}
	}
	labels := make([]string, 0, len(types))
	for _, typeCount := range types {
		if hasChildren[typeCount.Key] {
			labels = append(
				labels,
				fmt.Sprintf(
					"%s (%d; %d incl. children)",
					typeCount.Key,
					typeCount.Count,
					totals[typeCount.Key],
				),
			)
			continue
		}
		labels = append(labels, fmt.Sprintf("%s (%d)", typeCount.Key, typeCount.Count))
	}
	return labels
}

// Run runs the named tool on its JSON arguments. It never fails: problems come
// back as a result with an error code and {"error": "..."} as content.
// chatID is the chat the call belongs to; search_past leaves it out.
func (toolbox *Toolbox) Run(ctx context.Context, chatID int64, name, arguments string) ToolResult {
	for _, tool := range toolbox.tools {
		if tool.Spec.Name != name {
			continue
		}

		body, err := tool.Run(ctx, chatID, arguments)
		if err != nil {
			return errorResult(err)
		}

		if change, ok := body.(memories.ToolResult); ok {
			result := encodeResult(change.Body)
			result.Memory = &change.Change
			return result
		}
		return encodeResult(body)
	}
	return errorResult(llmtools.Failed(llmtools.CodeUnknownTool, "unknown tool %q", name))
}

// readFailedText is all the model learns of a store read failure; the cause
// stays in ErrMessage.
const readFailedText = "reading the stored data failed"

// errorResult turns err into a result. An error that isn't a toolError is a
// store read failure.
func errorResult(err error) ToolResult {
	failure, ok := errors.AsType[*llmtools.Error](err)
	if !ok {
		content := errorContent(readFailedText)
		return ToolResult{Content: content, ErrCode: llmtools.CodeReadFailed, ErrMessage: readFailedText + ": " + err.Error()}
	}
	return ToolResult{Content: errorContent(failure.Message), ErrCode: failure.Code, ErrMessage: failure.Message}
}

// errorContent is the {"error": message} body the model reads.
func errorContent(message string) string {
	content, _ := json.Marshal(map[string]string{"error": message}) // a string map always encodes
	return string(content)
}

// object is the list's JSON body: its fields, items under key and the note
// when there is one.
func listObject(list llmtools.List, items []json.RawMessage, note string) map[string]any {
	object := maps.Clone(list.Fields)
	if object == nil {
		object = map[string]any{}
	}
	object[list.Key] = items
	if note != "" {
		object["note"] = note
	}
	return object
}

// hint returns what the cut texts tell the model to do.
func listHint(list llmtools.List) string {
	if list.CutHint == "" {
		return "narrow the range"
	}
	return list.CutHint
}

// encodeResult encodes body as JSON, cutting a list that doesn't fit.
func encodeResult(body any) ToolResult {
	if list, ok := body.(llmtools.List); ok {
		return encodeList(list)
	}
	content, err := json.Marshal(body)
	if err != nil {
		return errorResult(err)
	}
	if len(content) > maxResultBytes {
		message := fmt.Sprintf("the result is %d bytes, over the %d limit", len(content), maxResultBytes)
		cut, _ := json.Marshal(map[string]string{"error": message, "note": cutNote}) // a string map always encodes
		return ToolResult{Content: string(cut), ErrCode: llmtools.CodeTruncated, ErrMessage: message}
	}
	return ToolResult{Content: string(content)}
}

// encodeList encodes {"<key>": [items]}. When that is over maxResultBytes it
// keeps the newest whole items that fit, adds the cut note and reports
// truncated.
func encodeList(list llmtools.List) ToolResult {
	encoded := make([]json.RawMessage, len(list.Items))
	for index, item := range list.Items {
		content, err := json.Marshal(item)
		if err != nil {
			return errorResult(err)
		}
		encoded[index] = content
	}
	whole, err := json.Marshal(listObject(list, encoded, ""))
	if err != nil {
		return errorResult(err)
	}
	if len(whole) <= maxResultBytes {
		return ToolResult{Content: string(whole)}
	}
	note := "result cut; " + listHint(list)
	first := newestThatFit(list, note, encoded)
	cut, err := json.Marshal(listObject(list, encoded[first:], note))
	if err != nil {
		return errorResult(err)
	}
	message := fmt.Sprintf(
		"result cut to the newest %d of %d items; %s",
		len(encoded)-first,
		len(encoded),
		listHint(list),
	)
	return ToolResult{
		Content:    string(cut),
		ErrCode:    llmtools.CodeTruncated,
		ErrMessage: message,
	}
}

// newestThatFit returns the index of the oldest item that still fits when the
// newest items are kept with the cut note, within maxResultBytes.
func newestThatFit(list llmtools.List, note string, encoded []json.RawMessage) int {
	empty, _ := json.Marshal(listObject(list, []json.RawMessage{}, note)) // fields hold strings and numbers: always encodes
	size, first := len(empty), len(encoded)
	for first > 0 {
		next := size + len(encoded[first-1])
		if first < len(encoded) {
			next += len(",")
		}
		if next > maxResultBytes {
			break
		}
		size, first = next, first-1
	}
	return first
}

// getChatArguments are get_chat's arguments.
type getChatArguments struct {
	ID *int64 `json:"id"`
}

// getChat returns one chat's messages, final replies and action lines,
// oldest first; a cut keeps the newest.
func (tools *Tools) getChat(ctx context.Context, _ int64, arguments string) (any, error) {
	var parsed getChatArguments
	if err := llmtools.DecodeArguments(arguments, &parsed); err != nil {
		return nil, err
	}
	if parsed.ID == nil {
		return nil, llmtools.Failed(llmtools.CodeBadArguments, "id is required")
	}
	chat, err := ChatByID(ctx, tools.database, *parsed.ID)
	if errors.Is(err, db.ErrNotFound) {
		return nil, llmtools.Failed(llmtools.CodeNotFound, "no chat with id %d", *parsed.ID)
	}
	if err != nil {
		return nil, err
	}
	rows, err := Messages(ctx, tools.database, chat.ID, 0)
	if err != nil {
		return nil, err
	}
	list := llmtools.List{
		Key:     "messages",
		Items:   make([]map[string]any, 0, len(rows)),
		CutHint: "older messages left out",
		Fields: map[string]any{
			"chat": map[string]any{
				"id":         chat.ID,
				"title":      chat.Title,
				"started_at": tools.localTime(chat.StartedAt),
			},
		},
	}
	for _, row := range rows {
		if role, text, ok := historyLine(row); ok {
			list.Items = append(list.Items, map[string]any{
				"date": tools.localTime(row.CreatedAt),
				"role": role,
				"text": text,
			})
		}
	}
	return list, nil
}

// historyLine returns the role and text get_chat shows for row: my messages,
// final replies and successful tool calls. ok is false for the rest.
func historyLine(row Message) (role, text string, ok bool) {
	switch {
	case row.Role == roleUser:
		return roleUser, row.Content, true
	case row.Role == roleAssistant && row.Content != "" && row.ToolCalls == "" && !row.IsError:
		return roleAssistant, row.Content, true
	case row.Role == roleTool && !row.IsError:
		return "action", formatters.ActionLine(row.ToolName, row.ToolArgs), true
	}
	return "", "", false
}
