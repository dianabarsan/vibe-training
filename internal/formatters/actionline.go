package formatters

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
)

// memoryActions are the memory tools whose line shows what was saved or
// removed: the verb and the argument shown after the key.
var memoryActions = map[string]struct{ verb, detail string }{
	"remember": {verb: "Saved", detail: "text"},
	"forget":   {verb: "Forgot", detail: "reason"},
}

// ActionLine is one line naming a successful tool call, worded like the Chat
// page's actionLine (web/src/features/chat/rowText.ts): the tool, then its
// id, search query and document type, date range, activity type and "(full)", e.g.
// "get_activity 123 (full)". remember and forget read "Saved <key>: <text>"
// and "Forgot <key>: <reason>".
func ActionLine(toolName, toolArgs string) string {
	var args map[string]any
	if json.Unmarshal([]byte(toolArgs), &args) != nil {
		// Arguments that aren't a JSON object show the tool name only.
		args = nil
	}
	if memoryAction, ok := memoryActions[toolName]; ok {
		key, detail := stringArg(args, "key"), stringArg(args, memoryAction.detail)
		if key != "" && detail != "" {
			return memoryAction.verb + " " + key + ": " + detail
		}
	}
	// search_past's type is a document type, shown after the query; remember's
	// type (fact or coach_note) is not shown; any other tool's type, such as
	// list_activities' activity type, comes after the date range.
	var query, documentType, otherType string
	switch toolName {
	case "search_past":
		query, documentType = stringArg(args, "query"), stringArg(args, "type")
		if query != "" {
			query = `"` + query + `"`
		}
	case "remember":
	default:
		otherType = stringArg(args, "type")
	}
	parts := []string{
		toolName,
		idArg(args),
		query,
		documentType,
		rangeArg(args),
		otherType,
	}
	if args["full"] == true {
		parts = append(parts, "(full)")
	}
	parts = slices.DeleteFunc(parts, func(part string) bool { return part == "" })
	return strings.Join(parts, " ")
}

// stringArg returns args[key] when it is a string, else "".
func stringArg(args map[string]any, key string) string {
	value, _ := args[key].(string)
	return value
}

// idArg returns the id argument when it is a number, else "".
func idArg(args map[string]any) string {
	id, ok := args["id"].(float64)
	if !ok {
		return ""
	}
	return strconv.FormatFloat(id, 'f', -1, 64)
}

// rangeArg returns "from – to", or whichever of the two is given.
func rangeArg(args map[string]any) string {
	from, to := stringArg(args, "from"), stringArg(args, "to")
	if from != "" && to != "" {
		return from + " – " + to
	}
	if from != "" {
		return from
	}
	return to
}
