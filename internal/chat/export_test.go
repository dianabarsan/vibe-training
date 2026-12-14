package chat

// The prompt's rule blocks, so tests check they are sent without copying
// wording that changes often.
const (
	MemoryRules = memoryRules
	SearchRules = searchRules
)

// TypeList is the system prompt's list of stored activity types.
var TypeList = typeList
