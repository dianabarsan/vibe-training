package memories

import (
	"fmt"
	"strings"
)

// PromptLines is the chat prompt's memory section: plain lines after the
// rules, an empty group left out, a chat entry's reason shown after its text;
// "" when there are no entries. entries are sorted by source, then key.
func PromptLines(entries []Memory) string {
	var block, conversations []string
	for _, entry := range entries {
		if entry.Source == SourceBlock {
			block = append(block, blockLine(entry))
		} else {
			conversations = append(conversations, chatLine(entry))
		}
	}
	var sections []string
	if len(block) > 0 {
		sections = append(sections, "About me (from my block):\n"+strings.Join(block, "\n"))
	}
	if len(conversations) > 0 {
		sections = append(sections, "From chats:\n"+strings.Join(conversations, "\n"))
	}
	if len(sections) == 0 {
		return ""
	}
	return "Memory:\n" + strings.Join(sections, "\n")
}

func blockLine(entry Memory) string {
	return fmt.Sprintf("- %s: %s%s", entry.Key, entry.Text, sinceSuffix(entry))
}

func chatLine(entry Memory) string {
	memoryType := "fact"
	if entry.Type == TypeCoachNote {
		memoryType = "coach note"
	}
	line := fmt.Sprintf("- %s (%s): %s", entry.Key, memoryType, entry.Text)
	if entry.Reason != "" {
		line += ". Reason: " + entry.Reason
	}
	return line + sinceSuffix(entry)
}

// sinceSuffix is " (since <date>[, approx])", or "" for an undated entry.
func sinceSuffix(entry Memory) string {
	if entry.Date == "" {
		return ""
	}
	if entry.Approx {
		return " (since " + entry.Date + ", approx)"
	}
	return " (since " + entry.Date + ")"
}
