package chats

// The prompt's rule blocks, so tests check they are sent without copying
// wording that changes often.
const (
	MemoryRules = memoryRules
	SearchRules = searchRules
)

// TypeList is the system prompt's list of stored activity types.
var TypeList = typeList

// NewFeatureWith is newFeature, for route tests over a scripted service.
var NewFeatureWith = newFeature

// SearchCandidates is searchCandidates, for the query's tests.
var SearchCandidates = searchCandidates

// SearchFilter is searchFilter, for the query's tests.
type SearchFilter = searchFilter

// Candidate is candidate, for the query's tests.
type Candidate = candidate
