package db_test

import (
	"slices"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

const testModel = "embed-v1"

func pendingPieces(t *testing.T, database *db.DB) []db.Document {
	t.Helper()
	pieces, err := database.PendingDocuments(t.Context(), testModel, 100)
	if err != nil {
		t.Fatalf("PendingDocuments: %v", err)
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
	database := openStore(t)
	conversation, first := mustCreateChat(t, database)
	second := addRow(t, database, chats.Message{ChatID: conversation.ID, Turn: 1, Role: "user", Content: "how was my week", CreatedAt: memoryAt})

	pieces := pendingPieces(t, database)

	if len(pieces) != 2 {
		t.Fatalf("pieces = %+v, want 2", pieces)
	}
	if pieces[0].LinkID != first.ID || pieces[0].Kind != db.KindUserMessage {
		t.Errorf("first piece = %+v, want user_message linked to %d", pieces[0], first.ID)
	}
	want := db.Document{
		ID:     pieces[1].ID,
		Kind:   db.KindUserMessage,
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
	database := openStore(t)
	conversation, _ := mustCreateChat(t, database)
	reply := addRow(t, database, chats.Message{
		ChatID:    conversation.ID,
		Turn:      1,
		Role:      "assistant",
		Content:   "Rest today.",
		CreatedAt: memoryAt,
	})

	pieces := pendingPieces(t, database)

	if len(pieces) != 2 || pieces[1].Kind != db.KindModelReply || pieces[1].Text != "Rest today." ||
		pieces[1].LinkID != reply.ID || pieces[1].ChatID != conversation.ID {
		t.Errorf("pieces = %+v, want a model_reply for %d", pieces, reply.ID)
	}
}

func TestToolCallRowWritesNoPiece(t *testing.T) {
	database := openStore(t)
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
	database := openStore(t)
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
	database := openStore(t)
	late := time.Date(2026, 12, 9, 23, 30, 0, 0, time.UTC)
	mustCreateChatAt(t, database, "late night", late)

	pieces := pendingPieces(t, database)

	if len(pieces) != 1 || pieces[0].Date != "2026-12-10 01:30:00" {
		t.Errorf("pieces = %+v, want date 2026-12-10 01:30:00", pieces)
	}
}

func pieceTexts(pieces []db.Document, kind string) []string {
	var texts []string
	for _, piece := range pieces {
		if piece.Kind == kind {
			texts = append(texts, piece.Date+"|"+piece.Text)
		}
	}
	return texts
}

func firstChatEntryID(t *testing.T, database *db.DB) int64 {
	t.Helper()
	entries, err := memories.Memories(t.Context(), database)
	if err != nil || len(entries) == 0 {
		t.Fatalf("Memories = %v, %v", entries, err)
	}
	return entries[0].ID
}

func TestArchiveWritesMemoryArchivePiece(t *testing.T) {
	entry := memories.Memory{
		Key:    "knee",
		Kind:   memories.KindFact,
		Text:   "left knee hurts on downhills",
		Reason: "felt it twice",
		Date:   "2026-11-20 08:00:00",
		Approx: true,
	}
	tests := []struct {
		name string
		kind string
		do   func(t *testing.T, database *db.DB, chatID int64)
		want string
	}{
		{
			name: "remember replaces an entry",
			kind: memories.KindFact,
			do: func(t *testing.T, database *db.DB, chatID int64) {
				replacement := entry
				replacement.Text = "knee is fine"
				remember(t, database, chatID, replacement, "no pain for a week")
			},
			want: "2026-11-20 08:00:00|knee (fact): left knee hurts on downhills. Reason: no pain for a week",
		},
		{
			name: "forget with a reason",
			kind: memories.KindFact,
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
			name: "page edit keeps the entry date",
			kind: memories.KindFact,
			do: func(t *testing.T, database *db.DB, _ int64) {
				edit := memories.MemoryEdit{Text: "new", Date: "2026-12-01 00:00:00", ArchiveReason: "typo"}
				if err := memories.EditMemory(t.Context(), database, firstChatEntryID(t, database), edit, memoryAt); err != nil {
					t.Fatalf("EditMemory: %v", err)
				}
			},
			want: "2026-11-20 08:00:00|knee (fact): left knee hurts on downhills. Reason: typo",
		},
		{
			name: "page delete of a coach note",
			kind: memories.KindCoachNote,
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
			database := openStore(t)
			conversation, _ := mustCreateChat(t, database)
			seeded := entry
			seeded.Kind = test.kind
			remember(t, database, conversation.ID, seeded, "")

			test.do(t, database, conversation.ID)

			pieces := pendingPieces(t, database)
			got := pieceTexts(pieces, db.KindMemoryArchive)
			if !slices.Equal(got, []string{test.want}) {
				t.Errorf("memory_archive = %q, want %q", got, test.want)
			}
			archiveID, err := database.LastArchiveID(t.Context())
			if err != nil {
				t.Fatalf("LastArchiveID: %v", err)
			}
			for _, piece := range pieces {
				if piece.Kind == db.KindMemoryArchive && (!piece.Approx || piece.ChatID != 0 || piece.LinkID != archiveID) {
					t.Errorf("piece = %+v, want approx, no chat, link %d", piece, archiveID)
				}
			}
		})
	}
}

func embeddedAt() time.Time {
	return time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
}

func embed(id int64, model string) db.Embedded {
	return db.Embedded{
		ID:         id,
		Vector:     []byte{0, 0, 128, 63},
		Model:      model,
		At:         embeddedAt(),
		Tokens:     7,
		DurationMS: 12,
	}
}

func TestPendingDocuments(t *testing.T) {
	database := openStore(t)
	conversation, _ := mustCreateChat(t, database)
	addAt(t, database, conversation.ID, "user", "two", memoryAt)
	addAt(t, database, conversation.ID, "user", "three", memoryAt)
	addAt(t, database, conversation.ID, "user", "four", memoryAt)
	pieces := pendingPieces(t, database)
	err := database.SaveEmbeddings(t.Context(), []db.Embedded{embed(pieces[0].ID, "old"), embed(pieces[1].ID, testModel)})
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
	limited, err := database.PendingDocuments(t.Context(), testModel, 1)
	if err != nil || len(limited) != 1 || limited[0].ID != pieces[0].ID {
		t.Errorf("limit 1 = %+v, %v, want the oldest", limited, err)
	}
}

func TestSaveEmbeddingsAndCounts(t *testing.T) {
	database := openStore(t)
	conversation, _ := mustCreateChat(t, database)
	addAt(t, database, conversation.ID, "user", "two", memoryAt)
	pieces := pendingPieces(t, database)

	if err := database.SaveEmbeddings(t.Context(), []db.Embedded{embed(pieces[0].ID, testModel)}); err != nil {
		t.Fatalf("SaveEmbeddings: %v", err)
	}

	embedded, pending, err := database.DocumentCounts(t.Context(), testModel)
	if err != nil || embedded != 1 || pending != 1 {
		t.Errorf("counts = %d, %d, %v, want 1, 1", embedded, pending, err)
	}
	embedded, pending, err = database.DocumentCounts(t.Context(), "other")
	if err != nil || embedded != 0 || pending != 2 {
		t.Errorf("other model counts = %d, %d, %v, want 0, 2", embedded, pending, err)
	}
	candidates, err := database.SearchCandidates(t.Context(), testModel, db.SearchFilter{})
	if err != nil || len(candidates) != 1 || !slices.Equal(candidates[0].Vector, []byte{0, 0, 128, 63}) {
		t.Errorf("candidates = %+v, %v, want the saved vector", candidates, err)
	}
}

func candidateTexts(candidates []db.Candidate) []string {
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
	entry := memories.Memory{Key: "k", Kind: memories.KindFact, Text: "t", Date: "2026-12-01 12:00:00"}
	remember(t, database, chatB.ID, entry, "")
	entry.Text = "t2"
	remember(t, database, chatB.ID, entry, "")
	var batch []db.Embedded
	for _, piece := range pendingPieces(t, database) {
		model := testModel
		if piece.Text == "b-stale" {
			model = "old"
		}
		batch = append(batch, embed(piece.ID, model))
	}
	if err := database.SaveEmbeddings(t.Context(), batch); err != nil {
		t.Fatalf("SaveEmbeddings: %v", err)
	}

	tests := []struct {
		name   string
		filter db.SearchFilter
		want   []string
	}{
		{"current model only", db.SearchFilter{}, []string{"a-reply", "a-start", "b-reply", "b-user", "k (fact): t"}},
		{"kind", db.SearchFilter{Kind: db.KindUserMessage}, []string{"a-start", "b-user"}},
		{"from edge", db.SearchFilter{From: "2026-12-02"}, []string{"b-reply", "b-user"}},
		{"to edge", db.SearchFilter{To: "2026-12-01"}, []string{"a-reply", "a-start", "k (fact): t"}},
		{"single day", db.SearchFilter{From: "2026-12-02", To: "2026-12-02"}, []string{"b-user"}},
		{"skip chat keeps memory archive", db.SearchFilter{SkipChat: chatA.ID}, []string{"b-reply", "b-user", "k (fact): t"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			candidates, err := database.SearchCandidates(t.Context(), testModel, test.filter)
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
	pieces := pendingPieces(t, database)
	if err := database.SaveEmbeddings(t.Context(), []db.Embedded{embed(pieces[0].ID, testModel)}); err != nil {
		t.Fatalf("SaveEmbeddings: %v", err)
	}

	candidates, err := database.SearchCandidates(t.Context(), testModel, db.SearchFilter{})

	if err != nil || len(candidates) != 1 || candidates[0].ChatID != conversation.ID {
		t.Errorf("candidates = %+v, %v, want chat %d", candidates, err, conversation.ID)
	}
}

func TestArchivePieceLeavesOutEntryReason(t *testing.T) {
	database := openStore(t)
	conversation, _ := mustCreateChat(t, database)
	entry := memories.Memory{Key: "knee", Kind: memories.KindFact, Text: "sore", Reason: "entry why", Date: "2026-11-20 08:00:00"}
	remember(t, database, conversation.ID, entry, "")
	if err := memories.DeleteMemory(t.Context(), database, firstChatEntryID(t, database), memoryAt); err != nil {
		t.Fatalf("DeleteMemory: %v", err)
	}

	got := pieceTexts(pendingPieces(t, database), db.KindMemoryArchive)

	if want := []string{"2026-11-20 08:00:00|knee (fact): sore"}; !slices.Equal(got, want) {
		t.Errorf("memory_archive = %q, want %q", got, want)
	}
}
