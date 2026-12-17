// Package history keeps the searchable pieces of past talk and embeds them
// in the background.
package history

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
)

const (
	// BatchSize is the most pieces sent in one embeddings call.
	BatchSize = 100
	// MaxEmbedChars is the most characters of a text that are embedded; the
	// stored piece keeps its full text.
	MaxEmbedChars = 8000

	errorTypeEmbedding = "embedding"
)

// ErrNotConnected is EmbedQuery's error when no LLM key is set.
var ErrNotConnected = errors.New("embeddings not connected: set LLM_API_KEY")

// Model is the embeddings client; *llmconnector.Client satisfies it.
type Model interface {
	Embed(ctx context.Context, model string, texts []string) (llmconnector.Embeddings, error)
}

// Status is the state of the pieces and the worker.
type Status struct {
	// Model is the embedding model in use.
	Model string
	// Embedded and Pending count the pieces with and without an embedding
	// from Model.
	Embedded, Pending int
	// Running is true while the worker is embedding.
	Running bool
	// Error is the last failure's message, "" when the last batch was fine.
	Error string
}

// Embedder embeds pending pieces in the background, one batch at a time.
type Embedder struct {
	database *db.DB
	client   Model
	model    string
	now      func() time.Time

	cancel context.CancelFunc
	group  sync.WaitGroup

	mutex     sync.Mutex
	running   bool
	lastError string
}

// NewEmbedder returns an embedder that embeds with model. A nil client means
// the LLM is not connected: pieces stay pending and are embedded at the first start with a key. Only a started
// embedder embeds pieces; any embedder embeds queries.
func NewEmbedder(database *db.DB, client Model, model string, now func() time.Time) *Embedder {
	return &Embedder{
		database: database,
		client:   client,
		model:    model,
		now:      now,
	}
}

// Model returns the embedding model.
func (embedder *Embedder) Model() string {
	return embedder.model
}

// Start runs the loop, which embeds the pending pieces each time waker is
// woken, and wakes it once, so pieces left pending by an earlier run, a
// failure or a model change are embedded.
func (embedder *Embedder) Start(waker *Waker) {
	ctx, cancel := context.WithCancel(context.Background())
	embedder.cancel = cancel
	embedder.group.Go(func() {
		embedder.run(ctx, waker)
	})
	waker.Wake()
}

// Shutdown cancels a running call and waits for the loop to end.
func (embedder *Embedder) Shutdown() {
	if embedder.cancel != nil {
		embedder.cancel()
	}
	embedder.group.Wait()
}

// Status returns the piece counts for the current model and the worker state.
func (embedder *Embedder) Status(ctx context.Context) (Status, error) {
	embedded, pending, err := GetEmbeddingCounts(ctx, embedder.database, embedder.model)
	if err != nil {
		return Status{}, err
	}
	embedder.mutex.Lock()
	defer embedder.mutex.Unlock()
	return Status{
		Model:    embedder.model,
		Embedded: embedded,
		Pending:  pending,
		Running:  embedder.running,
		Error:    embedder.lastError,
	}, nil
}

// EmbedQuery returns the vector of text, cut to MaxEmbedChars characters.
func (embedder *Embedder) EmbedQuery(ctx context.Context, text string) ([]float32, error) {
	if embedder.client == nil {
		return nil, ErrNotConnected
	}
	result, err := embedder.client.Embed(ctx, embedder.model, []string{cut(text)})
	if err != nil {
		return nil, err
	}
	return result.Vectors[0], nil
}

func (embedder *Embedder) run(ctx context.Context, waker *Waker) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-waker.signal:
			embedder.round(ctx)
		}
	}
}

// round embeds pending pieces until none is left. A failure ends it and is
// kept for Status; a cancelled call records nothing.
func (embedder *Embedder) round(ctx context.Context) {
	if embedder.client == nil {
		return
	}
	embedder.setRunning(true)
	defer embedder.setRunning(false)
	if err := embedder.embedPending(ctx); err != nil && ctx.Err() == nil {
		slog.Error("embedding failed", "model", embedder.model, "error", err)
		embedder.mutex.Lock()
		embedder.lastError = err.Error()
		embedder.mutex.Unlock()
	}
}

func (embedder *Embedder) setRunning(running bool) {
	embedder.mutex.Lock()
	defer embedder.mutex.Unlock()
	embedder.running = running
}

// embedPending embeds the pending pieces in batches of BatchSize, logging the
// progress after each batch, so a long re-embed after a model change shows in
// the log.
func (embedder *Embedder) embedPending(ctx context.Context) error {
	_, total, err := GetEmbeddingCounts(ctx, embedder.database, embedder.model)
	if err != nil {
		return err
	}
	for done := 0; done < total; {
		pieces, err := GetPendingPieces(ctx, embedder.database, embedder.model, BatchSize)
		if err != nil {
			return err
		}
		if len(pieces) == 0 {
			return nil
		}
		if err := embedder.embedBatch(ctx, pieces); err != nil {
			return err
		}
		done += len(pieces)
		slog.Info("embedding", "done", done, "total", total, "model", embedder.model)
	}
	return nil
}

// embedBatch embeds pieces in one call and saves the vectors, with the call's
// tokens and duration split between the pieces by text length. A failed call
// is recorded as an errors row linked to the first piece.
func (embedder *Embedder) embedBatch(ctx context.Context, pieces []Piece) error {
	texts := make([]string, len(pieces))
	lengths := make([]int, len(pieces))
	for index, piece := range pieces {
		texts[index] = cut(piece.Text)
		lengths[index] = utf8.RuneCountInString(texts[index])
	}
	result, err := embedder.client.Embed(ctx, embedder.model, texts)
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		return embedder.recordFailure(ctx, err, pieces)
	}
	at := embedder.now()
	tokens := shares(result.Tokens, lengths)
	durations := shares(int(result.Duration.Milliseconds()), lengths)
	embedded := make([]Embedded, len(pieces))
	for index, piece := range pieces {
		embedded[index] = Embedded{
			ID:         piece.ID,
			Vector:     Encode(result.Vectors[index]),
			Model:      embedder.model,
			At:         at,
			Tokens:     tokens[index],
			DurationMS: durations[index],
		}
	}
	if err := SaveEmbeddings(ctx, embedder.database, embedded); err != nil {
		return err
	}
	embedder.mutex.Lock()
	embedder.lastError = ""
	embedder.mutex.Unlock()
	return nil
}

// recordFailure stores the errors row of a failed call over pieces: code
// http_<status> with the provider's body, timeout, or failed. It returns the
// call's error with the row's message.
func (embedder *Embedder) recordFailure(ctx context.Context, err error, pieces []Piece) error {
	failure := errorlog.Error{
		At:      embedder.now(),
		Type:    errorTypeEmbedding,
		Code:    "failed",
		Message: fmt.Sprintf("%v (%d pieces)", err, len(pieces)),
		LinkID:  pieces[0].ID,
	}
	if providerErr, ok := errors.AsType[*llmconnector.ProviderError](err); ok {
		failure.Code = fmt.Sprintf("http_%d", providerErr.Status)
		failure.Detail = providerErr.Body
	} else if errors.Is(err, context.DeadlineExceeded) {
		failure.Code = "timeout"
	}
	if _, recordErr := errorlog.Add(ctx, embedder.database.SQL(), failure); recordErr != nil {
		slog.Error("record embedding error", "error", recordErr)
	}
	return errors.New(failure.Message)
}

// shares splits total between pieces in proportion to their lengths: each
// share is floored and the last piece gets the remainder, so the shares add
// up to total. Texts that are all empty leave the whole total to the last.
func shares(total int, lengths []int) []int {
	sum := 0
	for _, length := range lengths {
		sum += length
	}
	result := make([]int, len(lengths))
	given := 0
	last := len(lengths) - 1
	for index, length := range lengths[:last] {
		if sum == 0 {
			break
		}
		result[index] = total * length / sum
		given += result[index]
	}
	result[last] = total - given
	return result
}

// cut returns the first MaxEmbedChars characters of text.
func cut(text string) string {
	if utf8.RuneCountInString(text) <= MaxEmbedChars {
		return text
	}
	return string([]rune(text)[:MaxEmbedChars])
}
