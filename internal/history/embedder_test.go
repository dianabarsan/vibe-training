package history_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/history"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
)

const testModel = "embed-v1"

// testNow is the fixed clock of every embedder in these tests.
var testNow = time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

// answer is one scripted Embed result.
type answer func(ctx context.Context, texts []string) (llmconnector.Embeddings, error)

// vectorsOf answers with one vector per text, [rune count, 1], and the given
// tokens and duration.
func vectorsOf(tokens int, duration time.Duration) answer {
	return func(_ context.Context, texts []string) (llmconnector.Embeddings, error) {
		vectors := make([][]float32, len(texts))
		for index, text := range texts {
			vectors[index] = []float32{
				float32(utf8.RuneCountInString(text)),
				1,
			}
		}
		return llmconnector.Embeddings{Vectors: vectors, Tokens: tokens, Duration: duration}, nil
	}
}

// failing answers with err.
func failing(err error) answer {
	return func(context.Context, []string) (llmconnector.Embeddings, error) {
		return llmconnector.Embeddings{}, err
	}
}

// fakeModel answers from its script and records every call. Past the
// script's end it answers with vectorsOf(10, time.Second).
type fakeModel struct {
	mutex  sync.Mutex
	script []answer
	texts  [][]string
	models []string
}

func (model *fakeModel) Embed(ctx context.Context, name string, texts []string) (llmconnector.Embeddings, error) {
	model.mutex.Lock()
	model.texts = append(model.texts, texts)
	model.models = append(model.models, name)
	next := vectorsOf(10, time.Second)
	if len(model.script) > 0 {
		next, model.script = model.script[0], model.script[1:]
	}
	model.mutex.Unlock()
	return next(ctx, texts)
}

// calls returns the texts of every call so far.
func (model *fakeModel) calls() [][]string {
	model.mutex.Lock()
	defer model.mutex.Unlock()
	return slices.Clone(model.texts)
}

// modelNames returns the model name of every call so far.
func (model *fakeModel) modelNames() []string {
	model.mutex.Lock()
	defer model.mutex.Unlock()
	return slices.Clone(model.models)
}

func openStore(t *testing.T) (*db.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	database, err := db.Open(t.Context(), path, time.UTC)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	return database, path
}

// addPieces saves texts as the user messages of one new chat; each gets a
// piece. It returns the pending pieces, oldest first.
func addPieces(t *testing.T, database *db.DB, texts ...string) []history.Piece {
	t.Helper()
	conversation, _, err := chats.CreateChat(t.Context(), database, "chat", chats.Message{Role: "user", Content: texts[0], CreatedAt: testNow})
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	for _, text := range texts[1:] {
		_, err := chats.AddMessage(t.Context(), database, chats.Message{
			ChatID:    conversation.ID,
			Turn:      1,
			Role:      "user",
			Content:   text,
			CreatedAt: testNow,
		})
		if err != nil {
			t.Fatalf("AddMessage: %v", err)
		}
	}
	return pending(t, database, testModel)
}

func pending(t *testing.T, database *db.DB, model string) []history.Piece {
	t.Helper()
	pieces, err := history.GetPendingPieces(t.Context(), database, model, 1000)
	if err != nil {
		t.Fatalf("GetPendingPieces: %v", err)
	}
	return pieces
}

func newEmbedder(database *db.DB, client history.Model, model string) *history.Embedder {
	return history.NewEmbedder(database, client, model, func() time.Time { return testNow })
}

// runOnce starts embedder, lets its first round end and shuts it down.
func runOnce(embedder *history.Embedder) {
	embedder.Start(history.NewWaker())
	synctest.Wait()
	embedder.Shutdown()
}

func status(t *testing.T, embedder *history.Embedder) history.Status {
	t.Helper()
	got, err := embedder.Status(t.Context())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	return got
}

func embeddingErrors(t *testing.T, database *db.DB) []errorlog.Error {
	t.Helper()
	rows, err := errorlog.Recent(t.Context(), database.SQL(), "embedding", 10)
	if err != nil {
		t.Fatalf("Errors: %v", err)
	}
	return rows
}

// storedVector is one embedded piece's text and stored vector.
type storedVector struct {
	id   int64
	text string
	blob []byte
}

// storedEmbedding is the embedding columns of one documents row.
type storedEmbedding struct {
	model, at  string
	tokens, ms int
}

// storedEmbeddings reads the embedding columns of every piece by id, with a
// second connection to the database file at path.
func storedEmbeddings(t *testing.T, path string) map[int64]storedEmbedding {
	t.Helper()
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer conn.Close()
	rows, err := conn.QueryContext(
		t.Context(),
		`SELECT id, embedding_model, embedded_at, embed_tokens, embed_duration_ms FROM documents`,
	)
	if err != nil {
		t.Fatalf("query documents: %v", err)
	}
	defer rows.Close()
	found := map[int64]storedEmbedding{}
	for rows.Next() {
		var id int64
		var row storedEmbedding
		if err := rows.Scan(&id, &row.model, &row.at, &row.tokens, &row.ms); err != nil {
			t.Fatalf("scan documents: %v", err)
		}
		found[id] = row
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read documents: %v", err)
	}
	return found
}

func TestEmbedsPendingInBatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database, path := openStore(t)
		texts := make([]string, 250)
		for index := range texts {
			texts[index] = fmt.Sprintf("message %d", index)
		}
		addPieces(t, database, texts...)
		model := &fakeModel{}
		embedder := newEmbedder(database, model, testModel)

		runOnce(embedder)

		var sizes []int
		for _, call := range model.calls() {
			sizes = append(sizes, len(call))
		}
		if !slices.Equal(sizes, []int{100, 100, 50}) {
			t.Fatalf("call sizes = %v, want 100, 100, 50", sizes)
		}
		if !slices.Equal(slices.Concat(model.calls()...), texts) {
			t.Error("the calls did not send every text once, oldest first")
		}
		if names := model.modelNames(); slices.ContainsFunc(names, func(name string) bool { return name != testModel }) {
			t.Errorf("models = %v, want %q only", names, testModel)
		}
		if got := status(t, embedder); got != (history.Status{Model: testModel, Embedded: 250}) {
			t.Errorf("status = %+v, want 250 embedded, 0 pending", got)
		}
		stored := storedEmbeddings(t, path)
		var tokens, ms int
		for _, row := range stored {
			tokens, ms = tokens+row.tokens, ms+row.ms
			if row.model != testModel || !strings.HasPrefix(row.at, "2026-12-10T09:00:00") {
				t.Fatalf("stored = %+v, want model %q at the clock's time", row, testModel)
			}
		}
		if tokens != 30 || ms != 3000 {
			t.Errorf("totals = %d tokens, %d ms; want the calls' 30 and 3000", tokens, ms)
		}
		rows, err := database.SQL().QueryContext(t.Context(), `SELECT id, text, embedding FROM documents WHERE embedding_model = ?`, testModel)
		vectors, err := db.ScanAll(rows, err, func(rows *sql.Rows) (storedVector, error) {
			var row storedVector
			return row, rows.Scan(&row.id, &row.text, &row.blob)
		})
		if err != nil {
			t.Fatalf("read vectors: %v", err)
		}
		if len(vectors) != 250 {
			t.Fatalf("embedded pieces = %d, want 250", len(vectors))
		}
		for _, row := range vectors {
			want := []float32{
				float32(utf8.RuneCountInString(row.text)),
				1,
			}
			if got := history.Decode(row.blob); !slices.Equal(got, want) {
				t.Fatalf("piece %d vector = %v, want %v", row.id, got, want)
			}
		}
	})
}

func TestTokensSplitByLength(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database, path := openStore(t)
		pieces := addPieces(t, database, "a", "bb", "ccc")
		model := &fakeModel{script: []answer{vectorsOf(10, time.Second)}}

		runOnce(newEmbedder(database, model, testModel))

		stored := storedEmbeddings(t, path)
		// 10 tokens and 1000 ms over lengths 1, 2, 3: floor of each share, the
		// remainder to the last piece.
		want := [][2]int{{1, 166}, {3, 333}, {6, 501}}
		for index, piece := range pieces {
			row := stored[piece.ID]
			if got := [2]int{row.tokens, row.ms}; got != want[index] {
				t.Errorf("piece %d tokens, ms = %v, want %v", index, got, want[index])
			}
		}
	})
}

func TestEmptyTextsGiveTheLastPieceEverything(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database, path := openStore(t)
		pieces := addPieces(t, database, "", "")

		runOnce(newEmbedder(database, &fakeModel{}, testModel))

		stored := storedEmbeddings(t, path)
		first, last := stored[pieces[0].ID], stored[pieces[1].ID]
		if got := [4]int{first.tokens, first.ms, last.tokens, last.ms}; got != [4]int{0, 0, 10, 1000} {
			t.Errorf("tokens, ms = %v, want everything on the last piece", got)
		}
	})
}

func TestLongTextCut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database, _ := openStore(t)
		long := strings.Repeat("é", 9000)
		addPieces(t, database, long)
		model := &fakeModel{}

		runOnce(newEmbedder(database, model, testModel))

		calls := model.calls()
		if len(calls) != 1 || calls[0][0] != strings.Repeat("é", 8000) {
			t.Fatalf("sent %d calls, want 1 with the first 8,000 characters", len(calls))
		}
		var stored string
		if err := database.SQL().QueryRowContext(t.Context(), `SELECT text FROM documents`).Scan(&stored); err != nil {
			t.Fatalf("read piece: %v", err)
		}
		if stored != long {
			t.Errorf("stored text has %d characters, want the full 9,000", utf8.RuneCountInString(stored))
		}
	})
}

func TestFailureLeavesPendingAndRecords(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database, _ := openStore(t)
		pieces := addPieces(t, database, "one", "two", "three")
		providerErr := &llmconnector.ProviderError{Status: 503, Message: "down", Body: `{"error": "down"}`}
		model := &fakeModel{script: []answer{failing(providerErr)}}
		embedder := newEmbedder(database, model, testModel)
		waker := history.NewWaker()
		embedder.Start(waker)
		t.Cleanup(embedder.Shutdown)
		synctest.Wait()

		rows := embeddingErrors(t, database)
		if len(rows) != 1 {
			t.Fatalf("errors = %+v, want 1", rows)
		}
		want := errorlog.Error{
			ID:      rows[0].ID,
			At:      testNow,
			Type:    "embedding",
			Code:    "http_503",
			Message: "model provider returned status 503: down (3 pieces)",
			Detail:  `{"error": "down"}`,
			LinkID:  pieces[0].ID,
		}
		if !rows[0].At.Equal(want.At) {
			t.Errorf("at = %v, want %v", rows[0].At, want.At)
		}
		rows[0].At = testNow
		if rows[0] != want {
			t.Errorf("error = %+v, want %+v", rows[0], want)
		}
		wantStatus := history.Status{Model: testModel, Pending: 3, Error: want.Message}
		if got := status(t, embedder); got != wantStatus {
			t.Errorf("status = %+v, want %+v", got, wantStatus)
		}

		waker.Wake()
		synctest.Wait()

		if got := status(t, embedder); got != (history.Status{Model: testModel, Embedded: 3}) {
			t.Errorf("status after wake = %+v, want 3 embedded and no error", got)
		}
		if calls := model.calls(); len(calls) != 2 || !slices.Equal(calls[1], []string{"one", "two", "three"}) {
			t.Errorf("calls = %v, want the failed batch sent again", calls)
		}
	})
}

func TestFailureCodes(t *testing.T) {
	tests := []struct {
		err  error
		code string
	}{
		{fmt.Errorf("call: %w", context.DeadlineExceeded), "timeout"},
		{errors.New("connection refused"), "failed"},
	}
	for _, test := range tests {
		synctest.Test(t, func(t *testing.T) {
			database, _ := openStore(t)
			addPieces(t, database, "one")

			runOnce(newEmbedder(database, &fakeModel{script: []answer{failing(test.err)}}, testModel))

			rows := embeddingErrors(t, database)
			if len(rows) != 1 || rows[0].Code != test.code || rows[0].Message != test.err.Error()+" (1 pieces)" {
				t.Errorf("%v: errors = %+v, want code %q", test.err, rows, test.code)
			}
		})
	}
}

func TestModelChangeReembeds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database, _ := openStore(t)
		addPieces(t, database, "one", "two", "three")
		runOnce(newEmbedder(database, &fakeModel{}, "old"))
		model := &fakeModel{}
		embedder := newEmbedder(database, model, "new")
		if got := status(t, embedder); got != (history.Status{Model: "new", Pending: 3}) {
			t.Errorf("status before start = %+v, want 3 pending", got)
		}

		runOnce(embedder)

		if calls := model.calls(); len(calls) != 1 || len(calls[0]) != 3 || model.modelNames()[0] != "new" {
			t.Fatalf("calls = %v, want one with all 3 pieces", calls)
		}
		if got := status(t, embedder); got != (history.Status{Model: "new", Embedded: 3}) {
			t.Errorf("status = %+v, want 3 embedded", got)
		}
		if left := pending(t, database, "old"); len(left) != 3 {
			t.Errorf("pending for old = %d, want 3: every piece now has the new model", len(left))
		}
	})
}

func TestNotConnectedWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database, _ := openStore(t)
		addPieces(t, database, "one", "two")
		embedder := newEmbedder(database, nil, testModel)

		runOnce(embedder)

		if got := status(t, embedder); got != (history.Status{Model: testModel, Pending: 2}) {
			t.Errorf("status = %+v, want 2 pending", got)
		}
		if _, err := embedder.EmbedQuery(t.Context(), "knee"); !errors.Is(err, history.ErrNotConnected) {
			t.Errorf("EmbedQuery = %v, want ErrNotConnected", err)
		}
	})
}

func TestShutdownMidCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database, _ := openStore(t)
		addPieces(t, database, "one")
		blocked := func(ctx context.Context, _ []string) (llmconnector.Embeddings, error) {
			<-ctx.Done()
			return llmconnector.Embeddings{}, ctx.Err()
		}
		embedder := newEmbedder(database, &fakeModel{script: []answer{blocked}}, testModel)
		embedder.Start(history.NewWaker())
		synctest.Wait()
		if got := status(t, embedder); !got.Running {
			t.Errorf("status during the call = %+v, want running", got)
		}

		embedder.Shutdown()

		if got := status(t, embedder); got != (history.Status{Model: testModel, Pending: 1}) {
			t.Errorf("status = %+v, want 1 pending, not running, no error", got)
		}
		if rows := embeddingErrors(t, database); len(rows) != 0 {
			t.Errorf("errors = %+v, want none", rows)
		}
	})
}

// TestStoreFailures checks that a closed store, before the round or during
// the call (save, record error), ends the round without a panic or hang; Status
// then reports the closed store.
func TestStoreFailures(t *testing.T) {
	closing := func(database *db.DB, then answer) answer {
		return func(ctx context.Context, texts []string) (llmconnector.Embeddings, error) {
			if err := database.Close(); err != nil {
				return llmconnector.Embeddings{}, err
			}
			return then(ctx, texts)
		}
	}
	tests := []struct {
		name   string
		answer func(database *db.DB) answer
	}{
		{"count", nil},
		{"save", func(database *db.DB) answer { return closing(database, vectorsOf(1, time.Second)) }},
		{"record error", func(database *db.DB) answer { return closing(database, failing(errors.New("down"))) }},
	}
	for _, test := range tests {
		synctest.Test(t, func(t *testing.T) {
			database, _ := openStore(t)
			addPieces(t, database, "one")
			model := &fakeModel{}
			if test.answer == nil {
				if err := database.Close(); err != nil {
					t.Fatal(err)
				}
			} else {
				model.script = []answer{test.answer(database)}
			}
			embedder := newEmbedder(database, model, testModel)

			runOnce(embedder)

			if _, err := embedder.Status(t.Context()); err == nil {
				t.Errorf("%s: Status on a closed store = nil error", test.name)
			}
		})
	}
}

// TestGetPendingPiecesReadFailure checks a failed GetPendingPieces read ends the round
// before any call and is kept for Status.Error.
func TestGetPendingPiecesReadFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database, path := openStore(t)
		addPieces(t, database, "one")
		// GetPendingPieces joins messages; DocumentCounts does not.
		conn, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatalf("sql.Open: %v", err)
		}
		if _, err := conn.ExecContext(t.Context(), `ALTER TABLE messages RENAME TO gone`); err != nil {
			t.Fatalf("rename messages: %v", err)
		}
		if err := conn.Close(); err != nil {
			t.Fatal(err)
		}
		model := &fakeModel{}
		embedder := newEmbedder(database, model, testModel)

		runOnce(embedder)

		if calls := model.calls(); len(calls) != 0 {
			t.Errorf("calls = %v, want none", calls)
		}
		got := status(t, embedder)
		if got.Pending != 1 || !strings.Contains(got.Error, "pending documents") {
			t.Errorf("status = %+v, want 1 pending and the read error", got)
		}
	})
}

func TestEmbedQuery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		database, _ := openStore(t)
		model := &fakeModel{}
		embedder := newEmbedder(database, model, testModel)

		vector, err := embedder.EmbedQuery(t.Context(), strings.Repeat("é", 9000))
		if err != nil {
			t.Fatalf("EmbedQuery: %v", err)
		}
		if !slices.Equal(vector, []float32{8000, 1}) {
			t.Errorf("vector = %v, want the vector of the first 8,000 characters", vector)
		}
		if names := model.modelNames(); len(names) != 1 || names[0] != testModel || embedder.Model() != testModel {
			t.Errorf("models = %v, Model() = %q; want %q", names, embedder.Model(), testModel)
		}
		model.script = []answer{failing(errors.New("down"))}
		if _, err := embedder.EmbedQuery(t.Context(), "knee"); err == nil || err.Error() != "down" {
			t.Errorf("EmbedQuery = %v, want the call's error", err)
		}
	})
}
