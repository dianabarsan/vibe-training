package search_test

import (
	"slices"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/history"
	"github.com/dianabarsan/vibe-training/internal/memories"
	"github.com/dianabarsan/vibe-training/internal/search"
)

func candidateTexts(candidates []search.Candidate) []string {
	var texts []string
	for _, candidate := range candidates {
		texts = append(texts, candidate.Text)
	}
	slices.Sort(texts)
	return texts
}

func mustCreateChatAt(t *testing.T, database *db.DB, text string, at time.Time) (chats.Chat, chats.Message) {
	t.Helper()
	conversation, first, err := chats.CreateChat(t.Context(), database, "chat", userMessage(text, at))
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	return conversation, first
}

func addAt(t *testing.T, database *db.DB, chatID int64, role, content string, at time.Time) {
	t.Helper()
	addRow(t, database, chats.Message{ChatID: chatID, Turn: 1, Role: role, Content: content, CreatedAt: at})
}

func TestSearchCandidatesFilters(t *testing.T) {
	database := openStore(t)
	utc := func(day, hour, minute, second int) time.Time {
		return time.Date(2026, 12, day, hour, minute, second, 0, time.UTC)
	}
	// The test zone is UTC+2, so the local times are in the comments.
	chatA, _ := mustCreateChatAt(t, database, "a-start", time.Date(2026, 11, 30, 22, 30, 0, 0, time.UTC)) // 12-01 00:30:00
	addAt(t, database, chatA.ID, "assistant", "a-reply", utc(1, 21, 59, 59))                              // 12-01 23:59:59
	chatB, _ := mustCreateChatAt(t, database, "b-user", utc(1, 22, 0, 0))                                 // 12-02 00:00:00
	addAt(t, database, chatB.ID, "assistant", "b-reply", utc(3, 8, 0, 0))                                 // 12-03 10:00:00
	addAt(t, database, chatB.ID, "user", "b-stale", utc(2, 8, 0, 0))
	entry := memories.Memory{Key: "k", Type: memories.TypeFact, Text: "t", Date: "2026-12-01 12:00:00"}
	rememberEntry(t, database, chatB.ID, entry, "")
	entry.Text = "t2"
	rememberEntry(t, database, chatB.ID, entry, "")
	var batch []history.Embedded
	for _, piece := range pendingSearchPieces(t, database) {
		model := searchModel
		if piece.Text == "b-stale" {
			model = "old"
		}
		batch = append(batch, embedFor(piece.ID, model))
	}
	if err := history.SaveEmbeddings(t.Context(), database, batch); err != nil {
		t.Fatalf("SaveEmbeddings: %v", err)
	}

	tests := []struct {
		name   string
		filter search.SearchFilter
		want   []string
	}{
		{"current model only", search.SearchFilter{}, []string{"a-reply", "a-start", "b-reply", "b-user", "k (fact): t"}},
		{"type", search.SearchFilter{Type: history.TypeUserMessage}, []string{"a-start", "b-user"}},
		{"from edge", search.SearchFilter{From: "2026-12-02"}, []string{"b-reply", "b-user"}},
		{"to edge", search.SearchFilter{To: "2026-12-01"}, []string{"a-reply", "a-start", "k (fact): t"}},
		{"single day", search.SearchFilter{From: "2026-12-02", To: "2026-12-02"}, []string{"b-user"}},
		{"skip chat keeps memory archive", search.SearchFilter{SkipChat: chatA.ID}, []string{"b-reply", "b-user", "k (fact): t"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			candidates, err := search.SearchCandidates(t.Context(), database, searchModel, test.filter)
			if err != nil {
				t.Fatalf("SearchCandidates: %v", err)
			}
			if got := candidateTexts(candidates); !slices.Equal(got, test.want) {
				t.Errorf("candidates = %q, want %q", got, test.want)
			}
		})
	}
}

func TestSearchCandidatesChatID(t *testing.T) {
	database := openStore(t)
	conversation, _ := mustCreateChat(t, database)
	pieces := pendingSearchPieces(t, database)
	if err := history.SaveEmbeddings(t.Context(), database, []history.Embedded{embedFor(pieces[0].ID, searchModel)}); err != nil {
		t.Fatalf("SaveEmbeddings: %v", err)
	}

	candidates, err := search.SearchCandidates(t.Context(), database, searchModel, search.SearchFilter{})

	if err != nil || len(candidates) != 1 || candidates[0].ChatID != conversation.ID {
		t.Errorf("candidates = %+v, %v, want chat %d", candidates, err, conversation.ID)
	}
}

const searchModel = "embed-v1"

func pendingSearchPieces(t *testing.T, database *db.DB) []history.Piece {
	t.Helper()
	pieces, err := history.GetPendingPieces(t.Context(), database, searchModel, 100)
	if err != nil {
		t.Fatalf("GetPendingPieces: %v", err)
	}
	return pieces
}

func embedFor(id int64, model string) history.Embedded {
	return history.Embedded{ID: id, Vector: []byte{0, 0, 128, 63}, Model: model, At: time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)}
}

// rememberEntry saves a remember tool row with entry.
func rememberEntry(t *testing.T, database *db.DB, chatID int64, entry memories.Memory, reason string) {
	t.Helper()
	_, err := chats.AddMessageWithMemory(
		t.Context(), database,
		chats.Message{ChatID: chatID, Turn: 1, Role: "tool", ToolName: "remember", CreatedAt: time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)},
		memories.Change{Remember: &entry, Reason: reason},
	)
	if err != nil {
		t.Fatalf("AddMessageWithMemory: %v", err)
	}
}

func TestSearchCandidatesOnABrokenDatabase(t *testing.T) {
	database := openStore(t)
	if _, err := database.SQL().ExecContext(t.Context(), "DROP TABLE documents"); err != nil {
		t.Fatalf("drop documents: %v", err)
	}

	if _, err := search.SearchCandidates(t.Context(), database, "m", search.SearchFilter{}); err == nil {
		t.Error("SearchCandidates without a documents table succeeded")
	}
}
