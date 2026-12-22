# Embedding round: the code today

From `internal/search/embedder.go`, as it is now. For the refactor decisions 8 and 9 in `docs/designs/2026-12-13-refactor-findings.md`.

## 1. `run`: waits for a wake (line 136)

```go
func (embedder *Embedder) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-embedder.wake:
			embedder.round(ctx)
		}
	}
}
```

## 2. `Wake`: one-slot channel, never waits (line 100)

```go
// Wake asks the loop to embed the pending pieces. It never blocks.
func (embedder *Embedder) Wake() {
	select {
	case embedder.wake <- struct{}{}:
	default:
	}
}
```

## 3. `round`: one round, sets the running flag (line 148)

```go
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
		embedder.mu.Lock()
		embedder.lastError = err.Error()
		embedder.mu.Unlock()
	}
```

## 4. `embedPending`: the batches (line 169)

```go
}

// embedPending embeds the pending pieces in batches of BatchSize, logging the
// progress after each batch (decision 14).
func (embedder *Embedder) embedPending(ctx context.Context) error {
	_, total, err := embedder.db.DocumentCounts(ctx, embedder.model)
	if err != nil {
		return err
	}
	for done := 0; done < total; {
		pieces, err := embedder.db.PendingDocuments(ctx, embedder.model, BatchSize)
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
```

## Notes

- `embedPending` counts `total` once at the start and stops after that many
  pieces, so text saved during a round waits for the next wake (decision 9
  changes this).
- `defer embedder.setRunning(false)` in `round` clears the flag only after
  `embedPending` returns. Under "skip the signal if a round is running"
  (decision 8, Q3), a signal arriving between "nothing left" and that line
  would be skipped. Today `running` is used only by the status page, and
  wakes go through the one-slot channel, so nothing is skipped today.
- A failed batch returns an error, which ends `embedPending` and the round.
  Its pieces stay pending. If a round instead went on "until nothing is
  pending", it would read the same failed batch again, because pending
  pieces are read oldest first.


Proposed sketch: 

```go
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
		embedder.mu.Lock()
		embedder.lastError = err.Error()
		embedder.mu.Unlock()
	}
```


```go
}

// embedPending embeds the pending pieces in batches of BatchSize, logging the
// progress after each batch (decision 14).
func (embedder *Embedder) embedPending(ctx context.Context) error {
	total := 0
	for keepEmbedding := true; keepEmbedding; {
		pieces, err := embedder.db.PendingDocuments(ctx, embedder.model, BatchSize)
		if err != nil {
			return err
		}

		if len(pieces) == 0 {		
			embedder.setRunning(false)				
			break
		} 
		
		if err := embedder.embedBatch(ctx, pieces); err != nil {
			return err
		}
		total = total + len(pieces)
		slog.Info("embedding", "total", total, "model", embedder.model)
	}
		
	return nil
```