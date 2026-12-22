package chats

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/dianabarsan/vibe-training/internal/llmconnector"
)

// Message roles, as stored and as sent.
const (
	roleSystem    = "system"
	roleUser      = "user"
	roleAssistant = "assistant"
	roleTool      = "tool"
)

// interruptedResult stands in for a tool result the server never saved (it
// stopped between the call and its result): the provider rejects a tool call
// left unanswered.
const interruptedResult = `{"error": "interrupted"}`

// storedCall is one tool call in the messages.tool_calls column: the
// provider's wire shape, as sent.
type storedCall struct {
	ID       string         `json:"id"`
	Type     string         `json:"type"`
	Function storedFunction `json:"function"`
}

type storedFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// encodeCalls returns calls in the tool_calls column's form; empty for none.
func encodeCalls(calls []llmconnector.ToolCall) string {
	if len(calls) == 0 {
		return ""
	}
	stored := make([]storedCall, 0, len(calls))
	for _, call := range calls {
		stored = append(
			stored,
			storedCall{
				ID:       call.ID,
				Type:     "function",
				Function: storedFunction{Name: call.Name, Arguments: call.Arguments},
			},
		)
	}
	encoded, _ := json.Marshal(stored) // strings only: always encodes
	return string(encoded)
}

// decodeCalls reads a tool_calls column.
func decodeCalls(column string) ([]llmconnector.ToolCall, error) {
	if column == "" {
		return nil, nil
	}
	var stored []storedCall
	if err := json.Unmarshal([]byte(column), &stored); err != nil {
		return nil, fmt.Errorf("decode tool calls: %w", err)
	}
	calls := make([]llmconnector.ToolCall, 0, len(stored))
	for _, call := range stored {
		calls = append(calls, llmconnector.ToolCall{ID: call.ID, Name: call.Function.Name, Arguments: call.Function.Arguments})
	}
	return calls, nil
}

// resultKey finds the tool row answering one call of one model call.
type resultKey struct {
	turn, round int
	callID      string
}

// replay turns a chat's rows up to turn into the messages sent to the model.
// Rows of later turns are left out: a message sent mid-turn waits for its own
// turn. Rows go by turn, so that message follows the tool results of the
// turn it interrupted; each tool result follows its call, and a missing one
// is filled with interruptedResult. Failed model calls are left out.
func replay(rows []Message, turn int) ([]llmconnector.Message, error) {
	ordered := slices.DeleteFunc(slices.Clone(rows), func(row Message) bool { return row.Turn > turn })
	slices.SortStableFunc(ordered, func(first, second Message) int { return cmp.Compare(first.Turn, second.Turn) })
	results := map[resultKey]string{}
	for _, row := range ordered {
		key := resultKey{row.Turn, row.Round, row.ToolCallID}
		if _, seen := results[key]; row.Role == roleTool && !seen {
			results[key] = row.Content
		}
	}
	var messages []llmconnector.Message
	for _, row := range ordered {
		switch {
		case row.Role == roleUser:
			messages = append(messages, llmconnector.Message{Role: roleUser, Content: row.Content})
		case row.Role == roleAssistant && !row.IsError:
			calls, err := decodeCalls(row.ToolCalls)
			if err != nil {
				return nil, fmt.Errorf("row %d: %w", row.Seq, err)
			}
			messages = append(messages, llmconnector.Message{Role: roleAssistant, Content: row.Content, ToolCalls: calls})
			messages = appendResults(messages, results, row, calls)
		}
	}
	return messages, nil
}

// appendResults adds the result of each of assistant's calls.
func appendResults(
	messages []llmconnector.Message,
	results map[resultKey]string,
	assistant Message,
	calls []llmconnector.ToolCall,
) []llmconnector.Message {
	for _, call := range calls {
		content, ok := results[resultKey{assistant.Turn, assistant.Round, call.ID}]
		if !ok {
			content = interruptedResult
		}
		messages = append(messages, llmconnector.Message{Role: roleTool, Content: content, ToolCallID: call.ID})
	}
	return messages
}
