package history_test

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/history"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

func pendingPieces(t *testing.T, database *db.DB) []history.Piece {
	t.Helper()
	pieces, err := history.GetPendingPieces(t.Context(), database, testModel, 100)
	if err != nil {
		t.Fatalf("GetPendingPieces: %v", err)
	}
	return pieces
}

func addRow(t *testing.T, database *db.DB, message chats.Message) chats.Message {
	t.Helper()
	added, err := chats.AddMessage(t.Context(), database, message)
	if err != nil {
		t.Fatalf("AddMessage: %v", err)
	}
	return added
}

func TestUserMessageWritesPiece(t *testing.T) {
	database := openZonedStore(t)
	conversation, first := mustCreateChat(t, database)
	second := addRow(t, database, chats.Message{ChatID: conversation.ID, Turn: 1, Role: "user", Content: "how was my week", CreatedAt: memoryAt})

	pieces := pendingPieces(t, database)

	if len(pieces) != 2 {
		t.Fatalf("pieces = %+v, want 2", pieces)
	}
	if pieces[0].LinkID != first.ID || pieces[0].Type != history.TypeUserMessage {
		t.Errorf("first piece = %+v, want user_message linked to %d", pieces[0], first.ID)
	}
	want := history.Piece{
		ID:     pieces[1].ID,
		Type:   history.TypeUserMessage,
		Date:   "2026-12-09 11:00:00",
		Text:   "how was my week",
		LinkID: second.ID,
		ChatID: second.ChatID,
	}
	if pieces[1] != want {
		t.Errorf("piece = %+v, want %+v", pieces[1], want)
	}
}

func TestFinalReplyWritesPiece(t *testing.T) {
	database := openZonedStore(t)
	conversation, _ := mustCreateChat(t, database)
	reply := addRow(t, database, chats.Message{
		ChatID:    conversation.ID,
		Turn:      1,
		Role:      "assistant",
		Content:   "Rest today.",
		CreatedAt: memoryAt,
	})

	pieces := pendingPieces(t, database)

	if len(pieces) != 2 || pieces[1].Type != history.TypeModelReply || pieces[1].Text != "Rest today." ||
		pieces[1].LinkID != reply.ID || pieces[1].ChatID != conversation.ID {
		t.Errorf("pieces = %+v, want a model_reply for %d", pieces, reply.ID)
	}
}

func TestToolCallRowWritesNoPiece(t *testing.T) {
	database := openZonedStore(t)
	conversation, _ := mustCreateChat(t, database)
	addRow(t, database, chats.Message{
		ChatID:    conversation.ID,
		Turn:      1,
		Role:      "assistant",
		Content:   "Let me look.",
		ToolCalls: `[{"id":"call_1"}]`,
		CreatedAt: memoryAt,
	})
	addRow(t, database, chats.Message{ChatID: conversation.ID, Turn: 1, Role: "tool", Content: "{}", CreatedAt: memoryAt})

	if pieces := pendingPieces(t, database); len(pieces) != 1 {
		t.Errorf("pieces = %+v, want only the user message", pieces)
	}
}

func TestErrorRowWritesNoPiece(t *testing.T) {
	database := openZonedStore(t)
	conversation, _ := mustCreateChat(t, database)
	_, err := chats.AddErrorMessage(
		t.Context(), database,
		chats.Message{
			ChatID:    conversation.ID,
			Turn:      1,
			Role:      "assistant",
			Content:   "model failed",
			IsError:   true,
			CreatedAt: memoryAt,
		},
		errorlog.Error{At: memoryAt, Type: "model", Message: "model failed"},
	)
	if err != nil {
		t.Fatalf("AddErrorMessage: %v", err)
	}

	if pieces := pendingPieces(t, database); len(pieces) != 1 {
		t.Errorf("pieces = %+v, want only the user message", pieces)
	}
}

func TestPieceDateIsLocal(t *testing.T) {
	database := openZonedStore(t)
	late := time.Date(2026, 12, 9, 23, 30, 0, 0, time.UTC)
	if _, _, err := chats.CreateChat(t.Context(), database, "chat", userMessage("late night", late)); err != nil {
		t.Fatalf("CreateChat: %v", err)
	}

	pieces := pendingPieces(t, database)

	if len(pieces) != 1 || pieces[0].Date != "2026-12-10 01:30:00" {
		t.Errorf("pieces = %+v, want date 2026-12-10 01:30:00", pieces)
	}
}

func pieceTexts(pieces []history.Piece, documentType string) []string {
	var texts []string
	for _, piece := range pieces {
		if piece.Type == documentType {
			texts = append(texts, piece.Date+"|"+piece.Text)
		}
	}
	return texts
}

func firstChatEntryID(t *testing.T, database *db.DB) int64 {
	t.Helper()
	entries, err := memories.GetMemories(t.Context(), database)
	if err != nil || len(entries) == 0 {
		t.Fatalf("GetMemories = %v, %v", entries, err)
	}
	return entries[0].ID
}

func TestArchiveWritesMemoryArchivePiece(t *testing.T) {
	entry := memories.Memory{
		Key:    "knee",
		Type:   memories.TypeFact,
		Text:   "left knee hurts on downhills",
		Reason: "felt it twice",
		Date:   "2026-11-20 08:00:00",
		Approx: true,
	}
	tests := []struct {
		name       string
		memoryType string
		do         func(t *testing.T, database *db.DB, chatID int64)
		want       string
	}{
		{
			name:       "remember replaces an entry",
			memoryType: memories.TypeFact,
			do: func(t *testing.T, database *db.DB, chatID int64) {
				replacement := entry
				replacement.Text = "knee is fine"
				remember(t, database, chatID, replacement, "no pain for a week")
			},
			want: "2026-11-20 08:00:00|knee (fact): left knee hurts on downhills. Reason: no pain for a week",
		},
		{
			name:       "forget with a reason",
			memoryType: memories.TypeFact,
			do: func(t *testing.T, database *db.DB, chatID int64) {
				_, err := chats.AddMessageWithMemory(
					t.Context(), database,
					chats.Message{ChatID: chatID, Turn: 1, Role: "tool", CreatedAt: memoryAt},
					memories.Change{Forget: "knee", Reason: "healed"},
				)
				if err != nil {
					t.Fatalf("AddMessageWithMemory: %v", err)
				}
			},
			want: "2026-11-20 08:00:00|knee (fact): left knee hurts on downhills. Reason: healed",
		},
		{
			name:       "page edit keeps the entry date",
			memoryType: memories.TypeFact,
			do: func(t *testing.T, database *db.DB, _ int64) {
				edit := memories.MemoryEdit{Text: "new", Date: "2026-12-01 00:00:00", ArchiveReason: "typo"}
				if err := memories.EditMemory(t.Context(), database, firstChatEntryID(t, database), edit, memoryAt); err != nil {
					t.Fatalf("EditMemory: %v", err)
				}
			},
			want: "2026-11-20 08:00:00|knee (fact): left knee hurts on downhills. Reason: typo",
		},
		{
			name:       "page delete of a coach note",
			memoryType: memories.TypeCoachNote,
			do: func(t *testing.T, database *db.DB, _ int64) {
				if err := memories.DeleteMemory(t.Context(), database, firstChatEntryID(t, database), memoryAt); err != nil {
					t.Fatalf("DeleteMemory: %v", err)
				}
			},
			want: "2026-11-20 08:00:00|knee (coach note): left knee hurts on downhills",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			database := openZonedStore(t)
			conversation, _ := mustCreateChat(t, database)
			seeded := entry
			seeded.Type = test.memoryType
			remember(t, database, conversation.ID, seeded, "")

			test.do(t, database, conversation.ID)

			pieces := pendingPieces(t, database)
			got := pieceTexts(pieces, history.TypeMemoryArchive)
			if !slices.Equal(got, []string{test.want}) {
				t.Errorf("memory_archive = %q, want %q", got, test.want)
			}
			archiveID := lastArchiveID(t, database)
			for _, piece := range pieces {
				if piece.Type == history.TypeMemoryArchive && (!piece.Approx || piece.ChatID != 0 || piece.LinkID != archiveID) {
					t.Errorf("piece = %+v, want approx, no chat, link %d", piece, archiveID)
				}
			}
		})
	}
}

func embeddedAt() time.Time {
	return time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
}

func embed(id int64, model string) history.Embedded {
	return history.Embedded{
		ID:         id,
		Vector:     []byte{0, 0, 128, 63},
		Model:      model,
		At:         embeddedAt(),
		Tokens:     7,
		DurationMS: 12,
	}
}

func TestGetPendingPieces(t *testing.T) {
	database := openZonedStore(t)
	conversation, _ := mustCreateChat(t, database)
	addUserAt(t, database, conversation.ID, "two", memoryAt)
	addUserAt(t, database, conversation.ID, "three", memoryAt)
	addUserAt(t, database, conversation.ID, "four", memoryAt)
	pieces := pendingPieces(t, database)
	err := history.SaveEmbeddings(t.Context(), database, []history.Embedded{embed(pieces[0].ID, "old"), embed(pieces[1].ID, testModel)})
	if err != nil {
		t.Fatalf("SaveEmbeddings: %v", err)
	}

	pending := pendingPieces(t, database)

	var got []int64
	for _, piece := range pending {
		got = append(got, piece.ID)
	}
	if want := []int64{pieces[0].ID, pieces[2].ID, pieces[3].ID}; !slices.Equal(got, want) {
		t.Errorf("pending ids = %v, want %v", got, want)
	}
	limited, err := history.GetPendingPieces(t.Context(), database, testModel, 1)
	if err != nil || len(limited) != 1 || limited[0].ID != pieces[0].ID {
		t.Errorf("limit 1 = %+v, %v, want the oldest", limited, err)
	}
}

func TestSaveEmbeddingsAndCounts(t *testing.T) {
	database := openZonedStore(t)
	conversation, _ := mustCreateChat(t, database)
	addUserAt(t, database, conversation.ID, "two", memoryAt)
	pieces := pendingPieces(t, database)

	if err := history.SaveEmbeddings(t.Context(), database, []history.Embedded{embed(pieces[0].ID, testModel)}); err != nil {
		t.Fatalf("SaveEmbeddings: %v", err)
	}

	embedded, pending, err := history.GetEmbeddingCounts(t.Context(), database, testModel)
	if err != nil || embedded != 1 || pending != 1 {
		t.Errorf("counts = %d, %d, %v, want 1, 1", embedded, pending, err)
	}
	embedded, pending, err = history.GetEmbeddingCounts(t.Context(), database, "other")
	if err != nil || embedded != 0 || pending != 2 {
		t.Errorf("other model counts = %d, %d, %v, want 0, 2", embedded, pending, err)
	}
	var vector []byte
	if err := database.SQL().QueryRowContext(t.Context(), "SELECT embedding FROM documents WHERE embedding_model = ?", testModel).Scan(&vector); err != nil ||
		!slices.Equal(vector, []byte{0, 0, 128, 63}) {
		t.Errorf("vector = %v, %v, want the saved one", vector, err)
	}
}

func TestArchivePieceLeavesOutEntryReason(t *testing.T) {
	database := openZonedStore(t)
	conversation, _ := mustCreateChat(t, database)
	entry := memories.Memory{Key: "knee", Type: memories.TypeFact, Text: "sore", Reason: "entry why", Date: "2026-11-20 08:00:00"}
	remember(t, database, conversation.ID, entry, "")
	if err := memories.DeleteMemory(t.Context(), database, firstChatEntryID(t, database), memoryAt); err != nil {
		t.Fatalf("DeleteMemory: %v", err)
	}

	got := pieceTexts(pendingPieces(t, database), history.TypeMemoryArchive)

	if want := []string{"2026-11-20 08:00:00|knee (fact): sore"}; !slices.Equal(got, want) {
		t.Errorf("memory_archive = %q, want %q", got, want)
	}
}

var chatStart = time.Date(2026, 12, 8, 9, 0, 0, 0, time.FixedZone("east", 2*3600))

func userMessage(content string, at time.Time) chats.Message {
	return chats.Message{Role: "user", Content: content, CreatedAt: at}
}

func mustCreateChat(t *testing.T, database *db.DB) (chats.Chat, chats.Message) {
	t.Helper()
	conversation, first, err := chats.CreateChat(t.Context(), database, "chat", userMessage("hello", chatStart))
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	return conversation, first
}

var memoryAt = time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)

// remember saves a remember tool row with entry, as chat does.
func remember(t *testing.T, database *db.DB, chatID int64, entry memories.Memory, reason string) chats.Message {
	t.Helper()
	message, err := chats.AddMessageWithMemory(
		t.Context(), database,
		chats.Message{ChatID: chatID, Turn: 1, Role: "tool", ToolName: "remember", CreatedAt: memoryAt},
		memories.Change{Remember: &entry, Reason: reason},
	)
	if err != nil {
		t.Fatalf("AddMessageWithMemory: %v", err)
	}
	return message
}

// openZonedStore opens a fresh store in testZone, so tests notice a missing
// conversion to local time.
func openZonedStore(t *testing.T) *db.DB {
	t.Helper()
	database, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), time.FixedZone("test", 2*3600))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	return database
}

// lastArchiveID is the id of the newest memory_archive row.
func lastArchiveID(t *testing.T, database *db.DB) int64 {
	t.Helper()
	var id int64
	if err := database.SQL().QueryRowContext(t.Context(), `SELECT COALESCE(MAX(id), 0) FROM memory_archive`).Scan(&id); err != nil {
		t.Fatalf("last archive id: %v", err)
	}
	return id
}

func addUserAt(t *testing.T, database *db.DB, chatID int64, content string, at time.Time) {
	t.Helper()
	addRow(t, database, chats.Message{ChatID: chatID, Turn: 1, Role: "user", Content: content, CreatedAt: at})
}
