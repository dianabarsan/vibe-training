package store_test

import (
	"slices"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/store"
)

const testModel = "embed-v1"

func pendingPieces(t *testing.T, db *store.Store) []store.Document {
	t.Helper()
	pieces, err := db.PendingDocuments(t.Context(), testModel, 100)
	if err != nil {
		t.Fatalf("PendingDocuments: %v", err)
	}
	return pieces
}

func addRow(t *testing.T, db *store.Store, message store.Message) store.Message {
	t.Helper()
	added, err := db.AddMessage(t.Context(), message)
	if err != nil {
		t.Fatalf("AddMessage: %v", err)
	}
	return added
}

func TestUserMessageWritesPiece(t *testing.T) {
	db := openStore(t)
	chat, first := mustCreateChat(t, db, "chat")
	second := addRow(t, db, store.Message{ChatID: chat.ID, Turn: 1, Role: "user", Content: "how was my week", CreatedAt: memoryAt})

	pieces := pendingPieces(t, db)

	if len(pieces) != 2 {
		t.Fatalf("pieces = %+v, want 2", pieces)
	}
	if pieces[0].LinkID != first.ID || pieces[0].Kind != store.KindUserMessage {
		t.Errorf("first piece = %+v, want user_message linked to %d", pieces[0], first.ID)
	}
	want := store.Document{
		ID:     pieces[1].ID,
		Kind:   store.KindUserMessage,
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
	db := openStore(t)
	chat, _ := mustCreateChat(t, db, "chat")
	reply := addRow(t, db, store.Message{
		ChatID:    chat.ID,
		Turn:      1,
		Role:      "assistant",
		Content:   "Rest today.",
		CreatedAt: memoryAt,
	})

	pieces := pendingPieces(t, db)

	if len(pieces) != 2 || pieces[1].Kind != store.KindModelReply || pieces[1].Text != "Rest today." ||
		pieces[1].LinkID != reply.ID || pieces[1].ChatID != chat.ID {
		t.Errorf("pieces = %+v, want a model_reply for %d", pieces, reply.ID)
	}
}

func TestToolCallRowWritesNoPiece(t *testing.T) {
	db := openStore(t)
	chat, _ := mustCreateChat(t, db, "chat")
	addRow(t, db, store.Message{
		ChatID:    chat.ID,
		Turn:      1,
		Role:      "assistant",
		Content:   "Let me look.",
		ToolCalls: `[{"id":"call_1"}]`,
		CreatedAt: memoryAt,
	})
	addRow(t, db, store.Message{ChatID: chat.ID, Turn: 1, Role: "tool", Content: "{}", CreatedAt: memoryAt})

	if pieces := pendingPieces(t, db); len(pieces) != 1 {
		t.Errorf("pieces = %+v, want only the user message", pieces)
	}
}

func TestErrorRowWritesNoPiece(t *testing.T) {
	db := openStore(t)
	chat, _ := mustCreateChat(t, db, "chat")
	_, err := db.AddErrorMessage(
		t.Context(),
		store.Message{
			ChatID:    chat.ID,
			Turn:      1,
			Role:      "assistant",
			Content:   "model failed",
			IsError:   true,
			CreatedAt: memoryAt,
		},
		store.Error{At: memoryAt, Type: "model", Message: "model failed"},
	)
	if err != nil {
		t.Fatalf("AddErrorMessage: %v", err)
	}

	if pieces := pendingPieces(t, db); len(pieces) != 1 {
		t.Errorf("pieces = %+v, want only the user message", pieces)
	}
}

func TestPieceDateIsLocal(t *testing.T) {
	db := openStore(t)
	late := time.Date(2026, 12, 9, 23, 30, 0, 0, time.UTC)
	mustCreateChatAt(t, db, "late night", late)

	pieces := pendingPieces(t, db)

	if len(pieces) != 1 || pieces[0].Date != "2026-12-10 01:30:00" {
		t.Errorf("pieces = %+v, want date 2026-12-10 01:30:00", pieces)
	}
}

func pieceTexts(pieces []store.Document, kind string) []string {
	var texts []string
	for _, piece := range pieces {
		if piece.Kind == kind {
			texts = append(texts, piece.Date+"|"+piece.Text)
		}
	}
	return texts
}

func seedEntry(t *testing.T, db *store.Store, chatID int64, entry store.Memory, reason string) {
	t.Helper()
	remember(t, db, chatID, entry, reason)
}

func firstChatEntryID(t *testing.T, db *store.Store) int64 {
	t.Helper()
	memories, err := db.Memories(t.Context())
	if err != nil || len(memories) == 0 {
		t.Fatalf("Memories = %v, %v", memories, err)
	}
	return memories[0].ID
}

func TestArchiveWritesMemoryHistoryPiece(t *testing.T) {
	entry := store.Memory{
		Key:    "knee",
		Kind:   store.KindFact,
		Text:   "left knee hurts on downhills",
		Reason: "felt it twice",
		Date:   "2026-11-20 08:00:00",
		Approx: true,
	}
	tests := []struct {
		name string
		kind string
		do   func(t *testing.T, db *store.Store, chatID int64)
		want string
	}{
		{
			name: "remember replaces an entry",
			kind: store.KindFact,
			do: func(t *testing.T, db *store.Store, chatID int64) {
				replacement := entry
				replacement.Text = "knee is fine"
				remember(t, db, chatID, replacement, "")
			},
			want: "2026-11-20 08:00:00|knee (fact): left knee hurts on downhills. Reason: felt it twice",
		},
		{
			name: "forget with a reason",
			kind: store.KindFact,
			do: func(t *testing.T, db *store.Store, chatID int64) {
				_, err := db.AddMessageWithMemory(
					t.Context(),
					store.Message{ChatID: chatID, Turn: 1, Role: "tool", CreatedAt: memoryAt},
					store.MemoryChange{Forget: "knee", Reason: "healed"},
				)
				if err != nil {
					t.Fatalf("AddMessageWithMemory: %v", err)
				}
			},
			want: "2026-11-20 08:00:00|knee (fact): left knee hurts on downhills. Reason: felt it twice",
		},
		{
			name: "page edit keeps the entry date",
			kind: store.KindFact,
			do: func(t *testing.T, db *store.Store, _ int64) {
				edit := store.MemoryEdit{Text: "new", Date: "2026-12-01 00:00:00"}
				if err := db.EditMemory(t.Context(), firstChatEntryID(t, db), edit, memoryAt); err != nil {
					t.Fatalf("EditMemory: %v", err)
				}
			},
			want: "2026-11-20 08:00:00|knee (fact): left knee hurts on downhills. Reason: felt it twice",
		},
		{
			name: "page delete of a coach note",
			kind: store.KindCoachNote,
			do: func(t *testing.T, db *store.Store, _ int64) {
				if err := db.DeleteMemory(t.Context(), firstChatEntryID(t, db), memoryAt); err != nil {
					t.Fatalf("DeleteMemory: %v", err)
				}
			},
			want: "2026-11-20 08:00:00|knee (coach note): left knee hurts on downhills. Reason: felt it twice",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db := openStore(t)
			chat, _ := mustCreateChat(t, db, "chat")
			seeded := entry
			seeded.Kind = test.kind
			seedEntry(t, db, chat.ID, seeded, "")

			test.do(t, db, chat.ID)

			pieces := pendingPieces(t, db)
			got := pieceTexts(pieces, store.KindMemoryHistory)
			if !slices.Equal(got, []string{test.want}) {
				t.Errorf("memory_history = %q, want %q", got, test.want)
			}
			for _, piece := range pieces {
				if piece.Kind == store.KindMemoryHistory && (!piece.Approx || piece.ChatID != 0 || piece.LinkID == 0) {
					t.Errorf("piece = %+v, want approx, no chat, a link", piece)
				}
			}
		})
	}
}

func embeddedAt() time.Time {
	return time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
}

func embed(id int64, model string) store.Embedded {
	return store.Embedded{
		ID:         id,
		Vector:     []byte{0, 0, 128, 63},
		Model:      model,
		At:         embeddedAt(),
		Tokens:     7,
		DurationMS: 12,
	}
}

func TestPendingDocuments(t *testing.T) {
	db := openStore(t)
	chat, _ := mustCreateChat(t, db, "chat")
	addAt(t, db, chat.ID, "user", "two", memoryAt)
	addAt(t, db, chat.ID, "user", "three", memoryAt)
	addAt(t, db, chat.ID, "user", "four", memoryAt)
	pieces := pendingPieces(t, db)
	err := db.SaveEmbeddings(t.Context(), []store.Embedded{embed(pieces[0].ID, "old"), embed(pieces[1].ID, testModel)})
	if err != nil {
		t.Fatalf("SaveEmbeddings: %v", err)
	}

	pending := pendingPieces(t, db)

	var got []int64
	for _, piece := range pending {
		got = append(got, piece.ID)
	}
	if want := []int64{pieces[0].ID, pieces[2].ID, pieces[3].ID}; !slices.Equal(got, want) {
		t.Errorf("pending ids = %v, want %v", got, want)
	}
	limited, err := db.PendingDocuments(t.Context(), testModel, 1)
	if err != nil || len(limited) != 1 || limited[0].ID != pieces[0].ID {
		t.Errorf("limit 1 = %+v, %v, want the oldest", limited, err)
	}
}

func TestSaveEmbeddingsAndCounts(t *testing.T) {
	db := openStore(t)
	chat, _ := mustCreateChat(t, db, "chat")
	addAt(t, db, chat.ID, "user", "two", memoryAt)
	pieces := pendingPieces(t, db)

	if err := db.SaveEmbeddings(t.Context(), []store.Embedded{embed(pieces[0].ID, testModel)}); err != nil {
		t.Fatalf("SaveEmbeddings: %v", err)
	}

	embedded, pending, err := db.DocumentCounts(t.Context(), testModel)
	if err != nil || embedded != 1 || pending != 1 {
		t.Errorf("counts = %d, %d, %v, want 1, 1", embedded, pending, err)
	}
	embedded, pending, err = db.DocumentCounts(t.Context(), "other")
	if err != nil || embedded != 0 || pending != 2 {
		t.Errorf("other model counts = %d, %d, %v, want 0, 2", embedded, pending, err)
	}
	candidates, err := db.SearchCandidates(t.Context(), testModel, store.SearchFilter{})
	if err != nil || len(candidates) != 1 || !slices.Equal(candidates[0].Vector, []byte{0, 0, 128, 63}) {
		t.Errorf("candidates = %+v, %v, want the saved vector", candidates, err)
	}
}

func candidateTexts(candidates []store.Candidate) []string {
	var texts []string
	for _, candidate := range candidates {
		texts = append(texts, candidate.Text)
	}
	slices.Sort(texts)
	return texts
}

func mustCreateChatAt(t *testing.T, db *store.Store, text string, at time.Time) (store.Chat, store.Message) {
	t.Helper()
	chat, first, err := db.CreateChat(t.Context(), "chat", userMessage(text, at))
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	return chat, first
}

func addAt(t *testing.T, db *store.Store, chatID int64, role, content string, at time.Time) {
	t.Helper()
	addRow(t, db, store.Message{ChatID: chatID, Turn: 1, Role: role, Content: content, CreatedAt: at})
}

func TestSearchCandidatesFilters(t *testing.T) {
	db := openStore(t)
	utc := func(day, hour, minute, second int) time.Time {
		return time.Date(2026, 12, day, hour, minute, second, 0, time.UTC)
	}
	// The test zone is UTC+2, so the local times are in the comments.
	chatA, _ := mustCreateChatAt(t, db, "a-start", time.Date(2026, 11, 30, 22, 30, 0, 0, time.UTC)) // 12-01 00:30:00
	addAt(t, db, chatA.ID, "assistant", "a-reply", utc(1, 21, 59, 59))                              // 12-01 23:59:59
	chatB, _ := mustCreateChatAt(t, db, "b-user", utc(1, 22, 0, 0))                                 // 12-02 00:00:00
	addAt(t, db, chatB.ID, "assistant", "b-reply", utc(3, 8, 0, 0))                                 // 12-03 10:00:00
	addAt(t, db, chatB.ID, "user", "b-stale", utc(2, 8, 0, 0))
	entry := store.Memory{Key: "k", Kind: store.KindFact, Text: "t", Date: "2026-12-01 12:00:00"}
	seedEntry(t, db, chatB.ID, entry, "")
	entry.Text = "t2"
	remember(t, db, chatB.ID, entry, "")
	var batch []store.Embedded
	for _, piece := range pendingPieces(t, db) {
		model := testModel
		if piece.Text == "b-stale" {
			model = "old"
		}
		batch = append(batch, embed(piece.ID, model))
	}
	if err := db.SaveEmbeddings(t.Context(), batch); err != nil {
		t.Fatalf("SaveEmbeddings: %v", err)
	}

	tests := []struct {
		name   string
		filter store.SearchFilter
		want   []string
	}{
		{"current model only", store.SearchFilter{}, []string{"a-reply", "a-start", "b-reply", "b-user", "k (fact): t"}},
		{"kind", store.SearchFilter{Kind: store.KindUserMessage}, []string{"a-start", "b-user"}},
		{"from edge", store.SearchFilter{From: "2026-12-02"}, []string{"b-reply", "b-user"}},
		{"to edge", store.SearchFilter{To: "2026-12-01"}, []string{"a-reply", "a-start", "k (fact): t"}},
		{"single day", store.SearchFilter{From: "2026-12-02", To: "2026-12-02"}, []string{"b-user"}},
		{"skip chat keeps memory history", store.SearchFilter{SkipChat: chatA.ID}, []string{"b-reply", "b-user", "k (fact): t"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			candidates, err := db.SearchCandidates(t.Context(), testModel, test.filter)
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
	db := openStore(t)
	chat, _ := mustCreateChat(t, db, "chat")
	pieces := pendingPieces(t, db)
	if err := db.SaveEmbeddings(t.Context(), []store.Embedded{embed(pieces[0].ID, testModel)}); err != nil {
		t.Fatalf("SaveEmbeddings: %v", err)
	}

	candidates, err := db.SearchCandidates(t.Context(), testModel, store.SearchFilter{})

	if err != nil || len(candidates) != 1 || candidates[0].ChatID != chat.ID {
		t.Errorf("candidates = %+v, %v, want chat %d", candidates, err, chat.ID)
	}
}

func TestArchivePieceWithoutEntryReasonHasNoReasonPart(t *testing.T) {
	db := openStore(t)
	chat, _ := mustCreateChat(t, db, "chat")
	seedEntry(t, db, chat.ID, store.Memory{Key: "knee", Kind: store.KindFact, Text: "sore", Date: "2026-11-20 08:00:00"}, "")
	_, err := db.AddMessageWithMemory(
		t.Context(),
		store.Message{ChatID: chat.ID, Turn: 1, Role: "tool", CreatedAt: memoryAt},
		store.MemoryChange{Forget: "knee", Reason: "archive why"},
	)
	if err != nil {
		t.Fatalf("AddMessageWithMemory: %v", err)
	}

	got := pieceTexts(pendingPieces(t, db), store.KindMemoryHistory)

	if want := []string{"2026-11-20 08:00:00|knee (fact): sore"}; !slices.Equal(got, want) {
		t.Errorf("memory_history = %q, want %q", got, want)
	}
}
