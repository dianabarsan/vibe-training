package chat

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/formatters"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
	"github.com/dianabarsan/vibe-training/internal/search"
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

// searchSpecs are the past-search tools, in the order the model sees them
// after the memory tools (plan decision 18).
var searchSpecs = [2]toolSpec{
	{
		name: "search_past",
		description: "Searches my past chat messages, your past final replies and old memory entries by meaning. " +
			"Leaves out the current chat. Returns up to 5 hits, best first, each with date, approx, kind, text, " +
			"link_id, chat_id (messages only) and score; 'no matches' when nothing is close.",
		parameters: `{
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
}`,
		run: (*Tools).searchPast,
	},
	{
		name: "get_chat",
		description: "Returns one past chat: my messages, your final replies and action lines for tool calls, " +
			"oldest first. No tool results; read numbers again with the data tools.",
		parameters: `{
  "type": "object",
  "properties": {
    "id": {
      "type": "integer",
      "description": "chat_id from a search_past hit"
    }
  },
  "required": [
    "id"
  ],
  "additionalProperties": false
}`,
		run: (*Tools).getChat,
	},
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
func (tools *Tools) searchPast(ctx context.Context, chatID int64, arguments string) (any, error) {
	query, filter, err := parseSearch(arguments)
	if err != nil {
		return nil, err
	}
	filter.SkipChat = chatID
	vector, err := tools.searcher.EmbedQuery(ctx, query)
	if err != nil {
		return nil, llmtools.Failed(llmtools.CodeEmbedFailed, "embedding the query failed: %v", err)
	}
	candidates, err := tools.database.SearchCandidates(ctx, tools.searcher.Model(), filter)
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
func parseSearch(arguments string) (string, db.SearchFilter, error) {
	var parsed searchArguments
	if err := llmtools.DecodeArguments(arguments, &parsed); err != nil {
		return "", db.SearchFilter{}, err
	}
	if strings.TrimSpace(parsed.Query) == "" {
		return "", db.SearchFilter{}, llmtools.Failed(llmtools.CodeBadArguments, "query is required")
	}
	switch parsed.Kind {
	case "", db.KindUserMessage, db.KindModelReply, db.KindMemoryArchive:
	default:
		return "", db.SearchFilter{}, llmtools.Failed(
			llmtools.CodeBadArguments,
			"kind %q is not user_message, model_reply or memory_archive",
			parsed.Kind,
		)
	}
	filter := db.SearchFilter{Kind: parsed.Kind}
	if parsed.From != "" || parsed.To != "" {
		days, err := llmtools.CheckRange(parsed.From, parsed.To)
		if err != nil {
			return "", db.SearchFilter{}, err
		}
		filter.From, filter.To = days.From, days.To
	}
	return parsed.Query, filter, nil
}

// bestHits returns the candidates scoring above the cutoff, best first and
// newer first on a tie, at most maxHits.
func (tools *Tools) bestHits(vector []float32, candidates []db.Candidate) []searchHit {
	type scored struct {
		piece db.Document
		score float64
	}
	var kept []scored
	for _, candidate := range candidates {
		score := search.Cosine(vector, search.Decode(candidate.Vector))
		if score > tools.cutoff {
			kept = append(kept, scored{piece: candidate.Document, score: score})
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

// localTime formats moment as a local "YYYY-MM-DD HH:MM:SS".
func (tools *Tools) localTime(moment time.Time) string {
	return moment.In(tools.location).Format(time.DateTime)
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
