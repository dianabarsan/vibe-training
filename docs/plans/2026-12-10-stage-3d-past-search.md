# Stage 3d: Past search Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The model can search my past messages, its past final replies and old memory entries by meaning (`search_past`), and read a past chat (`get_chat`).

**Architecture:** A `documents` table holds one searchable piece per user message, per final reply and per archived chat memory entry, written in the same transaction as its source row. A background worker in a new `internal/search` package embeds pending pieces in batches through the OpenAI-compatible embeddings endpoint; the same worker re-embeds after a model change. `search_past` embeds the query, scores pieces by cosine similarity in Go and returns the best 5 above `SEARCH_CUTOFF`.

**Tech Stack:** Go 1.27 stdlib, SQLite (modernc) with goose, `testing/synctest`; React 19 (one action-line change).

**Spec:** `docs/designs/2026-12-08-stage-3-chat-context-design.md` (approved). Stage 3 is four plans: 3a, 3b, 3c (done), **3d past search (this plan)**.

## Global Constraints

- Follow `docs/guidelines/go.md` and `docs/guidelines/react.md`: wrapped calls, signatures and literals put one argument per line; JSON literals one value per line (single-key and model-text JSON may stay on one line); build JSON with the encoder.
- Standard SQL only, goose migrations. Times in tables: TEXT, fixed-width RFC 3339 UTC, except memory entry dates and `documents.date` (N1): local `YYYY-MM-DD HH:MM:SS`.
- Character limits count characters (`utf8.RuneCountInString`), never bytes.
- No retries of database failures; no extra code for very unlikely cases.
- Tests use `testing/synctest` for goroutines and timers, never `time.Sleep`.
- Never run the app on 8080: the app is 47813, Vite 47814.
- Never write the owner's personal data into fixtures, docs or requests.

## Review Focus

1. A message saved while the embeddings provider is down: the message and its piece are saved, the piece stays pending, an `errors` row is written, and the next message's wake embeds it. Test in Task 3.
2. `EMBEDDING_MODEL` changed between runs: on start every piece with the old model is embedded again; meanwhile `search_past` only scores pieces with the new model. Test in Task 3 (worker) and Task 4 (search).
3. An in-between assistant text (written alongside tool calls) or a failed assistant row: no piece. Test in Task 2.
4. `search_past` in a chat whose own messages match best: they are left out; hits come from other chats and the memory archive. Test in Task 4.
5. A memory entry edited on the Memory page (not by the model): its old version still becomes a `memory_archive` piece and the worker is woken. Test in Task 2 (piece) and Task 3 (wake).

## Open points

N1–N8 agreed 2026-12-10 (N1: local `YYYY-MM-DD HH:MM:SS`, as in 3c decision 7).

- **N1. `documents.date` format:** (agreed) local `YYYY-MM-DD HH:MM:SS`, like memory entry dates, for every kind (a message's `created_at` converted to local when its piece is written). `from`/`to` filters are then plain text comparisons, and results need no conversion. The store needs the zone: `store.Open(ctx, path, location)`. *Pick.* Other: RFC 3339 UTC like other tables (memory entry dates converted to UTC; results converted back).
- **N2. Who writes pieces:** (agreed) the store, in the same transaction as the source row: `appendMessage` writes a piece for a user row and for a final reply (assistant row with content, no tool calls, not an error); archiving a chat entry (remember replace, forget, page edit or delete) writes a `memory_archive` piece. The chat service wakes the worker after each saved row; the memory routes wake it after an edit or delete. *Pick.* Other: the chat service and server write pieces after the save (a second write, can be lost on a crash).
- **N3. One worker for everything:** (agreed) new pieces, failed pieces and pieces with an old model are all "pending" (`embedded_at` empty or `embedding_model` ≠ current). Each wake (start, or a new piece) embeds pending pieces in batches of 100 until none is left; any failure ends that round, and the next wake (next message or restart) carries on. *Pick.* This means a re-embed that fails mid-way also carries on at the next message, not only at the next start (decision 14 said next start).
- **N4. Errors rows for a failed batch:** (agreed) one `errors` row per failed call (type `embedding`, code `http_<status>` / `timeout` / `failed`, `link_id` = the first piece of the batch, message ends with "(<n> pieces)"). *Pick.* Other: one row per piece of the batch (up to 100 rows per failure, as the design's wording "each failure ... its link_id points to the pending documents row" reads literally).
- **N5. Package:** (agreed) a new `internal/search` package for the embed worker, the vector encoding and cosine scoring; the chat tools call it. *Pick.* Other: put it in `internal/chat`.
- **N6. Status `error`:** (agreed) the last failure's message kept in memory by the worker, cleared by the next successful batch; not stored. *Pick.*
- **N7. `get_chat` content:** (agreed) a failed tool call gets no action line (no error rows, decision 13); in-between assistant text is left out; action lines use the Chat page's wording, built by a Go copy of `actionLine` (successful remember/forget give `Saved …` / `Forgot …`). *Pick.*
- **N8. Trimmed `remember` / `forget` descriptions** (agreed) (decision 18): remember: "Saves an entry to memory; an existing entry with the same key is replaced. Returns the saved key and the replaced text, if any." forget: "Removes a chat entry from memory. Entries from my about-me block can't be removed. Returns the removed text." The parameter rules stay in the schemas as they are. *Pick.*

## File Structure

- `internal/config/config.go`: `EMBEDDING_MODEL`, `SEARCH_CUTOFF`.
- `internal/llm/embed.go`: the embeddings call.
- `internal/store/migrations/00010_documents.sql`, `internal/store/documents.go`: pieces, pending reads, embedding writes, counts, candidates.
- `internal/store/store.go`, `chats.go`, `memories.go`: zone on Open; piece writes.
- `internal/search/vector.go`, `internal/search/embedder.go`: encoding, cosine, the worker.
- `internal/chat/tools_search.go`, `internal/chat/actionline.go`, `tools.go`, `turn.go`, `service.go`, `prompt.go`, `tools_memory.go`: the two tools, chat id plumbing, wake, prompt rules, descriptions.
- `internal/server/search.go`, `server.go`, `memory.go`: status route, wake after memory edits.
- `cmd/vibe-training/main.go`: wiring and shutdown.
- `web/src/features/chat/rowText.ts`: action lines.
- `README.md`.

## Decisions (agreed 2026-12-10)

1. **No backfill** (agreed): 3d starts with an empty index. The one test chat and the (empty) `memory_archive` are not indexed; pieces are written from now on.
2. **Embedding model** (agreed): setting `EMBEDDING_MODEL`, default `openai/text-embedding-3-small`, called through `LLM_BASE_URL` with `LLM_API_KEY` (`POST /embeddings`, OpenAI shape).
3. **Embedding runs in the background** (agreed): a row and its piece are saved first; a worker embeds every pending piece, woken by each new piece. The turn never waits. A failed piece stays pending until the next wake.
4. **Batches of up to 100 pieces per call** (agreed): `embed_tokens` and `embed_duration_ms` are split between the pieces of a batch in proportion to their text length.
5. **`memory_archive` piece text** (agreed) is the prompt line: `easy_target (coach note): Easy pace 6:10/km. Reason: HR falling at the same pace`.
6. **Long text** (agreed): the first 8,000 characters are embedded; `documents.text` keeps the full text.
7. **Storage and score** (agreed): float32, little-endian, in the BLOB; cosine similarity. Only pieces with the current `embedding_model` are searched.
8. **Cutoff** (agreed): setting `SEARCH_CUTOFF`, default 0.35.
9. **`search_past` arguments** (agreed): `query` (required); `kind` (optional: `user_message`, `model_reply`, `memory_archive`); `from` / `to` (optional `YYYY-MM-DD`, local, same rules as the data tools). Without dates: all time.
10. **The current chat is left out** (agreed): one condition in the search query (`kind = 'memory_archive' OR messages.chat_id <> ?`). The turn loop passes the chat id to the tool code; the model never sends it.
11. **`search_past` result** (agreed): up to 5 hits, best first; text cut to 500 characters; score rounded to 2 decimals; `chat_id` on message hits; dates `YYYY-MM-DD HH:MM:SS` local.
    ```json
    {
      "hits": [
        {
          "kind": "user_message",
          "date": "2026-11-02 18:20:11",
          "approx": false,
          "text": "My left ankle hurts after the long run",
          "link_id": 412,
          "chat_id": 7,
          "score": 0.61
        },
        {
          "kind": "memory_archive",
          "date": "2026-03-01 00:00:00",
          "approx": true,
          "text": "injury_ankle (fact): Left ankle sore since March, no hills",
          "link_id": 3,
          "score": 0.48
        }
      ]
    }
    ```
    No hits above the cutoff: `{"hits": [], "note": "no matches"}`.
12. **A failed query embedding** (agreed) is a tool error with the new code `embed_failed` and the provider's message.
13. **`get_chat(id)` result** (agreed): my messages, final replies and action lines (built in Go with the Chat page's wording), oldest first; no tool results, no in-between text, no error rows. A cut result keeps the newest. Unknown id → `not_found`; the current chat is allowed.
    ```json
    {
      "chat": {
        "id": 7,
        "title": "My left ankle hurts after the long run",
        "started_at": "2026-11-02 18:20:11"
      },
      "messages": [
        {
          "date": "2026-11-02 18:20:11",
          "role": "user",
          "text": "My left ankle hurts after the long run"
        },
        {
          "date": "2026-11-02 18:20:15",
          "role": "action",
          "text": "get_activity 123 (full)"
        },
        {
          "date": "2026-11-02 18:20:19",
          "role": "assistant",
          "text": "Your long run was 21 km at 5:40/km ..."
        }
      ]
    }
    ```
14. **Re-embed after a model change** (agreed, changes design item 4): no UI. Chat is not blocked and the page doesn't know a re-embed is running; `search_past` finds only pieces already embedded with the new model until it ends. Changing the model is a deliberate, manual step with a server restart. The server logs progress (one line every 100 pieces, plus the end or failure). A failed call stops the job (logged, `errors` type `embedding`); it resumes on the next start.
15. **Pieces saved without an LLM key** (agreed) stay pending and are embedded at the first start with a key.
16. **Chat page action lines** (agreed): `search_past "ankle pain"` (plus `kind` and dates when given: `search_past "ankle pain" user_message 2026-10-01 – 2026-11-30`) and `get_chat 7`.
17. **Prompt rules** (agreed), added to the rules list:
    ```
    - When I refer to something from before, or you need my history (injuries, past advice, what I said), call search_past before answering. Use get_chat to read around a hit.
    - search_past finds my past messages, your past final replies and old memory entries. It does not search Garmin data; use the data tools for numbers.
    - A hit's date is when it was said (approx when worked out). Say when something was said if it matters.
    ```
18. **Tool descriptions** (agreed): the description says what the tool does and returns; each parameter is explained only in the schema.
    - `search_past` description: "Searches my past chat messages, your past final replies and old memory entries by meaning. Leaves out the current chat. Returns up to 5 hits, best first, each with date, approx, kind, text, link_id, chat_id (messages only) and score; 'no matches' when nothing is close." Schema: `query` (required) "what to look for, in plain words"; `kind` "only this kind: user_message, model_reply or memory_archive"; `from` "first day, local YYYY-MM-DD"; `to` "last day, local YYYY-MM-DD".
    - `get_chat` description: "Returns one past chat: my messages, your final replies and action lines for tool calls, oldest first. No tool results; read numbers again with the data tools." Schema: `id` (required) "chat_id from a search_past hit".
    - `remember` and `forget` (3c decision 36) are trimmed the same way: the descriptions keep what the tool does and returns; the parameter rules stay only in their schemas.
19. **Status endpoint** (agreed): `GET /api/search/status`, called by hand and documented in the README:
    ```json
    {
      "model": "openai/text-embedding-3-small",
      "embedded": 1240,
      "pending": 2560,
      "running": true,
      "error": ""
    }
    ```
    `embedded`: pieces embedded with the current model; `pending`: pieces not yet embedded with it (new, failed or old model); `running`: the worker is working; `error`: the last failure's message, "" when the last run was fine.
20. **The status endpoint needs login** (agreed), like every other route. The README shows logging in with curl and calling it with the cookie.
21. **`search_past` `kind` schema has an enum** (agreed in build) of the three kinds, like `remember`.
22. **`get_chat` `chat` header keys come sorted** (agreed in build): `id`, `started_at`, `title`; the decision 13 example order does not bind.
23. **Kind `memory_history` renamed `memory_archive`** (agreed in build), to match the table it comes from.
24. **A `memory_archive` piece's reason is `archive_reason`** (agreed in build): why the entry was replaced or removed, not why it was saved. No reason part when `archive_reason` is empty. Changes decision 5's example: `easy_target (coach note): Easy pace 6:10/km. Reason: new pace after the 10k test`.

## Tasks

### Task 1: Settings and the embeddings call

**Files:**
- Modify: `internal/config/config.go`; Test: `internal/config/config_test.go`
- Create: `internal/llm/embed.go`; Test: `internal/llm/embed_test.go`

**Interfaces:**
- Produces:
  ```go
  // config.Config gains
  EmbeddingModel string  // EMBEDDING_MODEL, default "openai/text-embedding-3-small"
  SearchCutoff   float64 // SEARCH_CUTOFF, default 0.35

  // package llm
  type Embeddings struct {
  	Vectors  [][]float32 // one per input, in input order
  	Tokens   int         // usage.prompt_tokens (0 when absent)
  	Duration time.Duration
  }
  func (client *Client) Embed(ctx context.Context, model string, texts []string) (Embeddings, error)
  ```

Behaviour: `POST <base>/embeddings` with `{"model": ..., "input": [...]}`; vectors are read by each item's `index`. Same timeout, auth header, `ProviderError` and embedded-error handling as `Chat` (reuse `post`). A count of vectors different from the inputs is an error. `SEARCH_CUTOFF` that isn't a number between 0 and 1 is a config error (like a bad `TZ`).

- [ ] **Step 1: Write the failing tests:** `TestLoadEmbeddingDefaults`, `TestLoadSearchCutoff` (valid "0.5"; "abc" and "1.5" → error); `TestEmbedSendsModelAndInput` (exact request body, auth header), `TestEmbedOrdersByIndex` (items out of order), `TestEmbedProviderError`, `TestEmbedWrongCount`.
- [ ] **Step 2: Run** `go test ./internal/config/ ./internal/llm/` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same — expected: PASS.
- [ ] **Step 5: Commit** `feat: embedding settings and embeddings call`.

### Task 2: Store — documents and piece writes

**Files:**
- Create: `internal/store/migrations/00010_documents.sql`, `internal/store/documents.go`; Test: `internal/store/documents_test.go`
- Modify: `internal/store/store.go` (`Open(ctx, path, location)`), `chats.go` (`appendMessage`), `memories.go` (archive), every `store.Open` caller (N1)

**Interfaces:**
- Produces:
  ```go
  const (
  	KindUserMessage   = "user_message"
  	KindModelReply    = "model_reply"
  	KindMemoryArchive = "memory_archive"
  )
  type Document struct {
  	ID       int64
  	Kind     string
  	Date     string // local "YYYY-MM-DD HH:MM:SS"
  	Approx   bool
  	Text     string
  	LinkID   int64
  	ChatID   int64 // message pieces only; 0 for memory_archive
  }
  type Embedded struct {
  	ID         int64
  	Vector     []byte // float32 little-endian (decision 7)
  	Model      string
  	At         time.Time
  	Tokens     int
  	DurationMS int
  }
  type Candidate struct {
  	Document
  	Vector []byte
  }
  type SearchFilter struct {
  	Kind      string // "" = any
  	From, To  string // local YYYY-MM-DD; "" = open
  	SkipChat  int64  // pieces of this chat are left out (decision 10)
  }

  func Open(ctx context.Context, path string, location *time.Location) (*Store, error)
  func (store *Store) PendingDocuments(ctx context.Context, model string, limit int) ([]Document, error) // oldest id first
  func (store *Store) SaveEmbeddings(ctx context.Context, embedded []Embedded) error
  func (store *Store) RecordEmbeddingError(ctx context.Context, failure Error) error // type embedding
  func (store *Store) DocumentCounts(ctx context.Context, model string) (embedded, pending int, err error)
  func (store *Store) SearchCandidates(ctx context.Context, model string, filter SearchFilter) ([]Candidate, error)
  ```

Schema (00010): `documents` with the design's columns (`id`, `kind`, `date`, `approx`, `text`, `link_id`, `embedding` BLOB, `embedding_model` NOT NULL DEFAULT '', `embedded_at`, `embed_tokens`, `embed_duration_ms`); index on (`kind`, `date`).

Behaviour:
- `appendMessage` (inside its transaction): a user row → `user_message` piece; an assistant row with content, no tool calls and not `is_error` → `model_reply` piece. `date` = `created_at` in the store's zone, `approx` false, `link_id` = the message id.
- Archiving a chat entry (all four paths through `copyChatEntry`) writes a `memory_archive` piece for the new archive row: `link_id` = its id; `date` and `approx` = the entry's; text = `key (fact): text` or `key (coach note): text`, plus `. Reason: <reason>` when there is one (decision 5).
- Pending = `embedded_at` empty or `embedding_model` ≠ `model` (N3). `SearchCandidates` returns embedded pieces with `embedding_model = model`, the filter applied (`from`/`to` as `date >= 'from 00:00:00'` and `date <= 'to 23:59:59'`), message pieces joined to `messages` for `ChatID`.

- [ ] **Step 1: Write the failing tests:**
  - `TestUserMessageWritesPiece`, `TestFinalReplyWritesPiece`, `TestToolCallRowWritesNoPiece` (in-between text with tool calls), `TestErrorRowWritesNoPiece` (Review Focus 3).
  - `TestPieceDateIsLocal` (a UTC `created_at` stored as local text in a non-UTC test zone).
  - `TestArchiveWritesMemoryArchivePiece` (remember replace, forget, page edit, page delete — Review Focus 5; text with and without reason; entry date and approx kept).
  - `TestPendingDocuments` (new, embedded with an old model → pending; embedded with the current → not).
  - `TestSaveEmbeddingsAndCounts`, `TestRecordEmbeddingError`.
  - `TestSearchCandidatesFilters` (kind, from/to edges, current model only, SkipChat leaves out that chat's pieces but keeps memory_archive).
- [ ] **Step 2: Run** `go test ./internal/store/` — expected: FAIL.
- [ ] **Step 3: Implement**, and update every `store.Open` caller.
- [ ] **Step 4: Run** `go test ./...` — expected: PASS.
- [ ] **Step 5: Commit** `feat(store): searchable pieces`.

### Task 3: The embed worker

**Files:**
- Create: `internal/search/vector.go`, `internal/search/embedder.go`; Test: `internal/search/*_test.go`
- Modify: `internal/chat/service.go` (wake after a saved row), `internal/server/memory.go` (wake after edit/delete), `cmd/vibe-training/main.go`

**Interfaces:**
- Consumes: Task 1 `Embed`; Task 2 store methods.
- Produces:
  ```go
  // package search
  const BatchSize = 100
  const MaxEmbedChars = 8000
  func Encode(vector []float32) []byte
  func Decode(blob []byte) []float32
  func Cosine(first, second []float32) float64

  type Model interface {
  	Embed(ctx context.Context, model string, texts []string) (llm.Embeddings, error)
  }
  type Status struct {
  	Model             string
  	Embedded, Pending int
  	Running           bool
  	Error             string
  }
  // NewEmbedder: client nil = not connected (pieces wait, decision 15).
  func NewEmbedder(db *store.Store, client Model, model string, now func() time.Time) *Embedder
  func (embedder *Embedder) Start()
  func (embedder *Embedder) Wake()
  func (embedder *Embedder) Status(ctx context.Context) (Status, error)
  func (embedder *Embedder) EmbedQuery(ctx context.Context, text string) ([]float32, error)
  func (embedder *Embedder) Model() string
  func (embedder *Embedder) Shutdown()
  ```

Behaviour:
- One goroutine and a 1-slot wake channel, like `memory.Splitter`. `Start` wakes once.
- A round: while `PendingDocuments(model, BatchSize)` returns pieces, embed their texts (each cut to `MaxEmbedChars` characters, decision 6), split tokens and duration in proportion to text length (decision 4), `SaveEmbeddings`, log `embedding: <done> / <total>` after each batch (decision 14). A failure ends the round: `RecordEmbeddingError` per N4, keep the message for `Status.Error` (N6), log it. A cancelled call records nothing.
- The chat service gets an optional waker (`interface{ Wake() }`, nil in tests) and calls it after each saved row; the memory routes call it after an edit or delete.

- [ ] **Step 1: Write the failing tests** (fake `Model`, real store, `synctest`):
  - `TestEncodeDecode`, `TestCosine` (same → 1, orthogonal → 0).
  - `TestEmbedsPendingInBatches` (250 pieces → calls of 100, 100, 50; counts 250 / 0; tokens split by length).
  - `TestLongTextCut` (9,000 characters → 8,000 sent; stored text unchanged).
  - `TestFailureLeavesPendingAndRecords` (Review Focus 1: provider error → errors row with link to the first piece, pieces pending, `Status.Error` set; the next `Wake` embeds them and clears `Error`).
  - `TestModelChangeReembeds` (Review Focus 2: pieces embedded with "old" → a new embedder with "new" embeds them all on `Start`).
  - `TestNotConnectedWaits`, `TestShutdownMidCall` (no errors row).
  - `TestChatSaveWakes`, `TestMemoryEditWakes` (Review Focus 5).
- [ ] **Step 2: Run** `go test ./internal/search/` — expected: FAIL.
- [ ] **Step 3: Implement**; main builds the embedder with the shared `llm.Client` (untyped nil without a key, as for the splitter), `Start()` after the store opens, `Shutdown()` deferred next to the splitter's.
- [ ] **Step 4: Run** `go test -race ./...` — expected: PASS.
- [ ] **Step 5: Commit** `feat(search): background embedding of pieces`.

### Task 4: `search_past` and `get_chat`

**Files:**
- Create: `internal/chat/tools_search.go`, `internal/chat/actionline.go`; Test: `internal/chat/tools_search_test.go`, `internal/chat/actionline_test.go`
- Modify: `internal/chat/tools.go` (`Run` gets the chat id; specs list), `internal/chat/turn.go` (passes `ChatID`), `internal/store/chats.go` (a read for get_chat if none fits)

**Interfaces:**
- Consumes: Task 2 `SearchCandidates`, `SearchFilter`, `Candidate`; Task 3 `search.Decode`, `search.Cosine`, `Embedder.EmbedQuery`.
- Produces:
  ```go
  func NewTools(db *store.Store, location *time.Location, now func() time.Time, searcher Searcher, cutoff float64) *Tools
  type Searcher interface {
  	EmbedQuery(ctx context.Context, text string) ([]float32, error)
  	Model() string
  }
  func (tools *Tools) Run(ctx context.Context, chatID int64, name, arguments string) ToolResult
  func ActionLine(toolName, toolArgs string) string // Go copy of the page's actionLine (N7)
  ```
  (Tools only run when the chat model is connected, which uses the same key, so `searcher` is never unconnected during a turn.)

Behaviour:
- `search_past` (decisions 9–12): check arguments like the data tools (`bad_arguments`, `bad_range`); embed the query (`embed_failed` with the provider's message on failure, logged like other tool errors); score every candidate; keep score > cutoff; best 5, ties by newer date; text cut to 500 characters; score rounded to 2 decimals; `chat_id` omitted for `memory_archive`. No hits: `{"hits": [], "note": "no matches"}`.
- `get_chat` (decision 13, N7): rows of the chat oldest first; user rows → `user`; assistant rows with content, no tool calls, not error → `assistant`; each successful tool row → `action` with `ActionLine(tool_name, tool_args)`; cut keeps the newest (existing cut helper). Unknown id → `not_found`. Dates local `YYYY-MM-DD HH:MM:SS`.
- Schemas and descriptions exactly as decision 18.

- [ ] **Step 1: Write the failing tests** (fake `Searcher` returning fixed vectors; pieces stored with known vectors):
  - `TestSearchPastBestFive` (7 pieces above cutoff → 5, best first, scores rounded).
  - `TestSearchPastCutoff` (all below → `{"hits": [], "note": "no matches"}`; cutoff from `NewTools`).
  - `TestSearchPastFilters` (kind, from/to; bad kind → `bad_arguments`; from > to → `bad_range`).
  - `TestSearchPastSkipsCurrentChat` (Review Focus 4).
  - `TestSearchPastCurrentModelOnly` (Review Focus 2: a piece with an old model's vector is not scored).
  - `TestSearchPastEmbedFailed`, `TestSearchPastTextCut`, `TestSearchPastMemoryArchiveHasNoChatID`.
  - `TestGetChat` (exact JSON for a chat with a user row, a tool call with in-between text, a successful and a failed tool row, a final reply), `TestGetChatNotFound`.
  - `TestActionLine` (same cases as `rowText.test.ts`, plus the Task 5 search lines).
- [ ] **Step 2: Run** `go test ./internal/chat/` — expected: FAIL.
- [ ] **Step 3: Implement**; update `Run` callers and `NewTools` callers.
- [ ] **Step 4: Run** `go test ./...` — expected: PASS.
- [ ] **Step 5: Commit** `feat(chat): search_past and get_chat`.

### Task 5: Status route, prompt, page and README

**Files:**
- Create: `internal/server/search.go`; Test: `internal/server/search_test.go`
- Modify: `internal/server/server.go`, `internal/chat/prompt.go` (+ test), `internal/chat/tools_memory.go` (N8), `web/src/features/chat/rowText.ts` (+ test), `README.md`, `CLAUDE.md` (layout: `internal/search/`), `.env.example`

**Interfaces:**
- Consumes: Task 3 `Embedder.Status`.

Behaviour:
- `GET /api/search/status` behind login (decision 20) answers decision 19's JSON from `Status`. Store failure → 500 like other routes.
- Prompt: decision 17's three lines appended to the rules list.
- `remember` / `forget` descriptions: N8 text.
- Page action lines (decision 16): `search_past "ankle pain"`, `search_past "ankle pain" user_message 2026-10-01 – 2026-11-30`, `get_chat 7`. The Go `ActionLine` (Task 4) gives the same.
- README: `EMBEDDING_MODEL`, `SEARCH_CUTOFF`; changing the model (restart, watch the logs, chat keeps working with thinner search); the status endpoint with curl login (decision 20); Privacy: message texts, final replies, archived memory entries and each search query go to the embeddings provider; Status line.

- [ ] **Step 1: Write the failing tests:** `TestSearchStatus` (exact JSON), `TestSearchStatusNeedsLogin` (401); `TestPromptHasSearchRules`; `TestMemoryToolDescriptions` (N8 text); `rowText.test.ts` cases for the three lines.
- [ ] **Step 2: Run** `make test` — expected: FAIL.
- [ ] **Step 3: Implement**, and write the README and CLAUDE.md changes.
- [ ] **Step 4: Run** `make test && make lint` — expected: both exit 0.
- [ ] **Step 5: Commit** `feat: search status route, prompt rules, action lines, README`.

### Final

- [ ] `/code-review high` on the whole branch, fix and re-review per `docs/guidelines/review.md`; after 3 rounds bring the rest to Diana.
- [ ] Delete `docs/plans/2026-12-10-stage-3d-past-search-questions.md`.
