package search

import (
	"cmp"
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
	"github.com/dianabarsan/vibe-training/internal/history"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

const (
	// maxHits is the most hits search_past returns.
	maxHits = 5
	// maxHitChars is the most characters of a hit's text search_past sends.
	maxHitChars = 500
	// scoreScale rounds hit scores to 2 decimals.
	scoreScale = 100
)

// Searcher embeds a search query with the model the stored pieces use.
type Searcher interface {
	EmbedQuery(ctx context.Context, text string) ([]float32, error)
	Model() string
}

// searchTools runs search_past over database: it embeds the query with
// searcher and keeps hits scoring above cutoff.
type searchTools struct {
	database *db.DB
	searcher Searcher
	cutoff   float64
}

func init() {
	llmtools.Register(buildTools)
}

// buildTools is the search feature's tool builder: search_past, embedding
// its query with model.
func buildTools(env llmtools.Env, model llmconnector.Model, _ garminconnector.Garmin) []llmtools.Tool {
	searcher := history.NewEmbedder(env.DB, model, env.Config.EmbeddingModel, env.Now)
	return NewTools(env.DB, searcher, env.Config.SearchCutoff)
}

// NewTools returns search_past over database, embedding its query with
// searcher and keeping hits scoring above cutoff. The app builds it through
// the registry; chat's tests call it with a fake searcher.
func NewTools(database *db.DB, searcher Searcher, cutoff float64) []llmtools.Tool {
	tools := &searchTools{database: database, searcher: searcher, cutoff: cutoff}
	return []llmtools.Tool{{Spec: searchPastSpec, Run: tools.searchPast}}
}

// searchPastSpec is search_past as the model sees it.
var searchPastSpec = llmconnector.Tool{
	Name: "search_past",
	Description: "Searches my past chat messages, your past final replies and old memory entries by meaning. " +
		"Leaves out the current chat. Returns up to 5 hits, best first, each with date, approx, kind, text, " +
		"link_id, chat_id (messages only) and score; 'no matches' when nothing is close.",
	Parameters: json.RawMessage(`{
  "type": "object",
  "properties": {
    "query": {
      "type": "string",
      "description": "what to look for, in plain words"
    },
    "kind": {
      "type": "string",
      "enum": [
        "user_message",
        "model_reply",
        "memory_archive"
      ],
      "description": "only this kind: user_message, model_reply or memory_archive"
    },
    "from": {
      "type": "string",
      "description": "first day, local YYYY-MM-DD"
    },
    "to": {
      "type": "string",
      "description": "last day, local YYYY-MM-DD"
    }
  },
  "required": [
    "query"
  ],
  "additionalProperties": false
}`),
}

// searchArguments are search_past's arguments.
type searchArguments struct {
	Query string `json:"query"`
	Kind  string `json:"kind"`
	From  string `json:"from"`
	To    string `json:"to"`
}

// searchHit is one search_past hit; ChatID is left out for memory_archive.
type searchHit struct {
	Kind   string  `json:"kind"`
	Date   string  `json:"date"`
	Approx bool    `json:"approx"`
	Text   string  `json:"text"`
	LinkID int64   `json:"link_id"`
	ChatID int64   `json:"chat_id,omitempty"`
	Score  float64 `json:"score"`
}

// searchResult is search_past's body.
type searchResult struct {
	Hits []searchHit `json:"hits"`
	Note string      `json:"note,omitempty"`
}

// searchPast scores the stored pieces against the query, leaving out
// chatID's own messages.
func (tools *searchTools) searchPast(ctx context.Context, chatID int64, arguments string) (any, error) {
	query, filter, err := parseSearch(arguments)
	if err != nil {
		return nil, err
	}
	filter.SkipChat = chatID
	vector, err := tools.searcher.EmbedQuery(ctx, query)
	if err != nil {
		return nil, llmtools.Failed(llmtools.CodeEmbedFailed, "embedding the query failed: %v", err)
	}
	candidates, err := searchCandidates(ctx, tools.database, tools.searcher.Model(), filter)
	if err != nil {
		return nil, err
	}
	hits := tools.bestHits(vector, candidates)
	if len(hits) == 0 {
		return searchResult{Hits: []searchHit{}, Note: "no matches"}, nil
	}
	return searchResult{Hits: hits}, nil
}

// parseSearch checks search_past's arguments: a query, a known kind and,
// when dates are given, a range checked like the data tools'.
func parseSearch(arguments string) (string, searchFilter, error) {
	var parsed searchArguments
	if err := llmtools.DecodeArguments(arguments, &parsed); err != nil {
		return "", searchFilter{}, err
	}
	if strings.TrimSpace(parsed.Query) == "" {
		return "", searchFilter{}, llmtools.Failed(llmtools.CodeBadArguments, "query is required")
	}
	switch parsed.Kind {
	case "", history.KindUserMessage, history.KindModelReply, history.KindMemoryArchive:
	default:
		return "", searchFilter{}, llmtools.Failed(
			llmtools.CodeBadArguments,
			"kind %q is not user_message, model_reply or memory_archive",
			parsed.Kind,
		)
	}
	filter := searchFilter{Kind: parsed.Kind}
	if parsed.From != "" || parsed.To != "" {
		days, err := llmtools.CheckRange(parsed.From, parsed.To)
		if err != nil {
			return "", searchFilter{}, err
		}
		filter.From, filter.To = days.From, days.To
	}
	return parsed.Query, filter, nil
}

// bestHits returns the candidates scoring above the cutoff, best first and
// newer first on a tie, at most maxHits.
func (tools *searchTools) bestHits(vector []float32, candidates []candidate) []searchHit {
	type scored struct {
		piece history.Piece
		score float64
	}
	var kept []scored
	for _, found := range candidates {
		score := Cosine(vector, history.Decode(found.Vector))
		if score > tools.cutoff {
			kept = append(kept, scored{piece: found.Piece, score: score})
		}
	}
	slices.SortStableFunc(kept, func(first, second scored) int {
		return cmp.Or(
			cmp.Compare(second.score, first.score),
			cmp.Compare(second.piece.Date, first.piece.Date),
		)
	})
	hits := make([]searchHit, 0, min(len(kept), maxHits))
	for _, hit := range kept[:min(len(kept), maxHits)] {
		hits = append(hits, searchHit{
			Kind:   hit.piece.Kind,
			Date:   hit.piece.Date,
			Approx: hit.piece.Approx,
			Text:   firstChars(hit.piece.Text, maxHitChars),
			LinkID: hit.piece.LinkID,
			ChatID: hit.piece.ChatID,
			Score:  math.Round(hit.score*scoreScale) / scoreScale,
		})
	}
	return hits
}

// firstChars returns the first limit characters of text.
func firstChars(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit])
}
