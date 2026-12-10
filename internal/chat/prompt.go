package chat

import (
	"fmt"
	"time"

	"github.com/dianabarsan/vibe-training/internal/store"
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

// memoryRules end the Rules list (plan decision 34).
const memoryRules = `- Save facts about me and your coaching judgments with remember as soon as they come up. Don't ask first.
- A coach note needs a reason: what in my data or my words led to it.
- Keys name the topic, not the judgment (easy_target, not easy_too_fast). Reuse the existing key for the same topic; the new entry replaces the old.
- Never save numbers you calculated or read from tools; read them again when needed.
- Entries "About me (from my block)" are mine. If I say something that changes one, tell me to update my block on the Memory page.
- If a key is under both headings with different values, tell me and ask which is right.
- Use forget when an entry is no longer true, with the reason.`

// roundCapMessage goes to the model in the call after the last allowed round.
const roundCapMessage = "You have used the 8 tool rounds this turn allows. Answer now with what you have."

// systemPrompt builds the prompt for one model call: now in location, the
// data state (decision 13) and the stored activity types with counts.
func systemPrompt(
	now time.Time,
	location *time.Location,
	fresh bool,
	typeList string,
	memories []store.Memory,
) string {
	today := now.In(location).Format("Monday, 2006-01-02, 15:04") + " (" + location.String() + ")"
	prompt := fmt.Sprintf(promptTemplate, today, dataState(fresh), typeList) + "\n" + memoryRules
	if lines := memoryLines(memories); lines != "" {
		prompt += "\n\n" + lines
	}
	return prompt
}

// dataState is the prompt's data value.
func dataState(fresh bool) string {
	if fresh {
		return "fresh"
	}
	return "stale"
}
