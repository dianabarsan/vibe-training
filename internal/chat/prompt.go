package chat

import (
	"fmt"
	"time"
)

// promptTemplate is the 3b system prompt (plan: "System prompt text"). Its
// verbs are the date line, the data state and the activity types.
const promptTemplate = `You are a running and strength coach for one person. Answer briefly and plainly.

Today: %s.
Units: km, min/km, kg.
data: %s

Rules:
- Read every number about my training, sleep and health through the tools. Never guess or invent one.
- Ask the tools for the narrowest date range that answers the question.
- If your own calculation disagrees with a number the app gives, say so plainly: it means a fault somewhere.
- When data is stale or a tool says something is missing, say that the newest data may be missing.
- Activity types: use these keys for list_activities' type filter: %s.`

// roundCapMessage goes to the model in the call after the last allowed round.
const roundCapMessage = "You have used the 8 tool rounds this turn allows. Answer now with what you have."

// systemPrompt builds the prompt for one model call: now in location, the
// data state (decision 13) and the stored activity types with counts.
func systemPrompt(now time.Time, location *time.Location, fresh bool, typeList string) string {
	today := now.In(location).Format("Monday, 2006-01-02, 15:04") + " (" + location.String() + ")"
	return fmt.Sprintf(promptTemplate, today, dataState(fresh), typeList)
}

// dataState is the prompt's data value.
func dataState(fresh bool) string {
	if fresh {
		return "fresh"
	}
	return "stale"
}
