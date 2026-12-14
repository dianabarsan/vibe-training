# Refactor to one package per feature: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Move the Go server from one package per kind of code (`server`, `store`, `chat`) to one package per feature, so a new feature is its own package plus one line in `main.go`.

**Architecture:** Each feature (`garminsync`, `memories`, `history`, `chats`, `search`) holds its routes, its queries, its `tools.go` and its worker, and is started with `Start(env, llmClient, garmin, …)`. `server.New` takes one list of features and wraps every route in the login check. Tools register in `init` with `llmtools.Register` and are built once at startup.

**Tech Stack:** Go 1.27, `net/http.ServeMux`, SQLite with goose migrations, golangci-lint, gotestsum.

**Spec:** `docs/designs/2026-12-13-refactor-design.md` (approved 2026-12-13). Reasons for each decision: `docs/designs/2026-12-13-refactor-findings.md` (decisions 1–15).

## Global Constraints

- Follow `docs/guidelines/go.md`, including the new rules: descriptive names, functions that work together sit next to each other, blank lines between logical steps inside a function.
- After every task: `make lint` reports nothing and `make test-go` passes (coverage gate included).
- Never run the app on port 8080; the app uses 47813, Vite 47814.
- Commit only when the user asks. Every task ends by stopping and showing the user the change.
- Review loop (`docs/guidelines/review.md`): a fresh `feature-dev:code-reviewer` after every task; `/code-review high` on the whole branch at the end; at most 3 rounds, then bring it to the user.
- Branch: `unsloppify-attempt` (it also carries the uncommitted lint work; that stays, P7).
- What the user sees may change (D6); the only route change planned is `/api/search/status` → `/api/history/status`.
- Not in this refactor: broadcast (decisions 7, 8), the embedding round until nothing is pending (decision 9), rethinking action lines.
- Writes to another feature's table go through that feature's functions; reads may join any table (decision 10). One known exception: chat's data file writes `memories` and `memory_archive` (P2, `docs/future-issues.md`).
- A package-level variable named like a package hides it: after `store` becomes `db`, parameters and fields named `db` are renamed `database`.

## Review Focus

1. **Shutdown order.** On Ctrl-C: the HTTP server stops taking requests, live streams end, chat turns finish, workers stop, then the database closes. A turn still writing after the database closes is the failure to watch. Test in Task 14.
2. **All or nothing.** A message, its document and its error are saved in one transaction (`history.Add` and `errorlog.Add` take the caller's `*sql.Tx`). A failure in the second write must roll back the first. Tests in Tasks 8 and 12.
3. **A feature that is never imported registers no tools.** With `init` registration, dropping a feature from `main.go` silently drops its tools. Test in Task 14 that the built tool list holds every expected tool name.
4. **Every feature route needs login.** A route added by any feature, called without a session, answers 401. Test in Task 6 with a fake feature.
5. **The clock.** Features read time only through `env.Now`; a test that fixes `env.Now` sees that time in prompts, sync windows and saved rows. Covered by each feature's moved tests; Task 15 checks no `time.Now()` is left in `internal/` outside `main.go` wiring.

---

### Task 1: `store` becomes `db`, with exported generic helpers

**Files:**
- Move: `internal/store/` → `internal/db/` (all files, `git mv`), package `db`.
- Modify: every importer (`internal/chat`, `internal/memory`, `internal/search`, `internal/garminsync`, `internal/server`, `cmd/vibe-training`).

**Interfaces:**
- Produces: `type DB struct` (was `Store`); `func Open(ctx context.Context, path string, location *time.Location) (*DB, error)`; `func (database *DB) Close() error`; `func (database *DB) SQL() *sql.DB`; `func (database *DB) Location() *time.Location`; `func (database *DB) InTx(ctx context.Context, work func(*sql.Tx) error) error`; exported helpers `FormatTime`, `ParseTime`, `CheckLimit`, `CountBy`, `ScanAll` (were lower-case in `store.go`). All query methods keep their names for now, on `*DB`.

- [ ] **Step 1:** `git mv internal/store internal/db`; change `package store` to `package db`; rename `Store` to `DB`; export the helpers above and add `SQL()`, `Location()`, `InTx` (rename of `inTx`).
- [ ] **Step 2:** Update importers; rename parameters and fields named `db`/`store` of this type to `database`.
- [ ] **Step 3:** Run `make lint && make test-go`. Expected: both pass, same test count as before (736).
- [ ] **Step 4:** Stop and show the user the change.

### Task 2: `llm` becomes `llmconnector`

**Files:**
- Move: `internal/llm/` → `internal/llmconnector/`, package `llmconnector`.
- Modify: importers in `chat`, `memory`, `search`, `cmd/vibe-training`.

**Interfaces:**
- Produces: `llmconnector.Client` with `Chat`, `ForceTool`, `Embed` (unchanged); new `type Model interface { Chat(...); ForceTool(...); Embed(...) }` with the three exact method sets of `Client`, so every feature takes the same client type and tests pass fakes.

- [ ] **Step 1:** `git mv`, rename the package, add `Model`.
- [ ] **Step 2:** Run `make lint && make test-go`. Expected: pass.
- [ ] **Step 3:** Stop and show the user the change.

### Task 3: `garminconnector` holds the Garmin API client and its request counter

**Files:**
- Create: `internal/garminconnector/garmin.go`, `garmin_test.go` (from `internal/garminsync/garmin.go`, `garmin_test.go`).
- Modify: `internal/garminsync/worker.go`, `record.go`, `helpers_test.go` (fake), `cmd/vibe-training/main.go` (`newWorker`).

**Interfaces:**
- Produces: `type Garmin interface` with today's five methods plus `RequestCount() int` and `ResetRequestCount()`; `func NewGarmin(apiKey string) Garmin` (builds its own `RequestCounter` inside); `RequestCounter` moves here.
- `garminsync.New` loses its `counter` parameter and reads the count from the client.

- [ ] **Step 1: Failing test** in `garminconnector/garmin_test.go`: `TestNewGarminCountsRequests` — a client pointed at an `httptest` server makes two calls; assert `RequestCount() == 2`; after `ResetRequestCount()`, assert `0`.
- [ ] **Step 2:** Run `go test ./internal/garminconnector/ -run TestNewGarminCountsRequests`. Expected: FAIL (package missing).
- [ ] **Step 3:** Move the code; the fake Garmin in `garminsync` tests gains the two methods; `garminsync` reads `garmin.RequestCount()` where it read the counter.
- [ ] **Step 4:** Run `make lint && make test-go`. Expected: pass.
- [ ] **Step 5:** Stop and show the user the change.

### Task 4: `cmd/hash-password`, and `main.go` with one run mode

**Files:**
- Create: `cmd/hash-password/main.go` (from `internal/auth/hashcmd.go`), `cmd/hash-password/main_test.go` (from `hashcmd_test.go`).
- Delete: `internal/auth/hashcmd.go`, `hashcmd_test.go`.
- Modify: `cmd/vibe-training/main.go` (drop `hashPasswordCommand` and the argument check), `README.md:52` (`go run ./cmd/hash-password`), `CLAUDE.md` (layout line).

- [ ] **Step 1:** Move the test first; run `go test ./cmd/hash-password/`. Expected: FAIL (no code).
- [ ] **Step 2:** Move the code; remove the mode from `main.go`.
- [ ] **Step 3:** Run `make lint && make test-go`; run `printf secret | go run ./cmd/hash-password` and check a bcrypt hash (`$2…`) prints.
- [ ] **Step 4:** Stop and show the user the change.

### Task 5: `formatters` holds units and action lines

**Files:**
- Move: `internal/chat/units.go`, `units_internal_test.go`, `actionline.go`, `actionline_test.go` → `internal/formatters/`.
- Modify: callers in `internal/chat`.

**Interfaces:**
- Produces: the functions chat calls today, exported from `formatters` (names kept, first letter upper-case).

- [ ] **Step 1:** Move files and tests; export what chat calls.
- [ ] **Step 2:** Run `make lint && make test-go`. Expected: pass.
- [ ] **Step 3:** Stop and show the user the change.

### Task 6: `server.Feature`, one list, `helpers.go`, tests split by concern

**Files:**
- Create: `internal/server/helpers.go`, `internal/server/feature_test.go`.
- Move: login, logout, `/api/me` and the login check from `internal/server/auth.go` to `internal/auth/login.go` (+ `auth_test.go`, `auth_internal_test.go` → `internal/auth/`); `auth` stays out of the feature list (O1).
- Modify: `internal/server/server.go`, `data.go`, `chats.go`, `memory.go`, `search.go` (each group becomes a `Feature` value inside `server` for now), `server_test.go`, `cmd/vibe-training/main.go`.

**Interfaces:**
- Produces:
  - `type Feature interface { Routes() map[string]http.HandlerFunc }` (key `"METHOD /path"`).
  - `type StreamEnder interface { EndStreams() }`; `func EndStreams(features []Feature)` calls it on every feature that has it (the one shutdown section, decision 6).
  - `func New(cfg config.Config, files fs.FS, features []Feature) http.Handler`: open routes (`/healthz`, login, logout) unwrapped; every feature route and `/api/me` wrapped in the login check; `/api/` catch-all 404; web app.
  - `auth.NewLogin(cfg config.Config) *Login` with `Login(writer, request)`, `Logout(...)`, `Me(...)`, `RequireLogin(next http.Handler) http.Handler`; `server.New` uses them.
  - In `helpers.go`: `WriteJSON(writer, status, value)`, `WriteError(writer, status, message)`, `ReadBody(writer, request, target) bool`, `InternalError(writer, what, err)`, `MaxBodyBytes`.
- Two features registering the same `"METHOD /path"` panics at startup (ServeMux does this already; keep it).

- [ ] **Step 1: Failing tests** in `feature_test.go` with `fakeFeature{routes}`:
  - `TestFeatureRouteNeedsLogin`: `GET /api/fake` without a cookie → 401.
  - `TestFeatureRouteWithLogin`: after login → 200 and the fake handler ran.
  - `TestUnknownAPIPathIs404`: `GET /api/nothing` with login → 404.
  - `TestOpenRoutesNeedNoLogin`: `/healthz` → 200, `POST /api/login` reachable without a cookie.
  - `TestEndStreamsCallsEveryStreamEnder`: two features, one a `StreamEnder`; it is called once.
- [ ] **Step 2:** Run `go test ./internal/server/ -run 'Feature|Unknown|OpenRoutes|EndStreams'`. Expected: FAIL (types missing).
- [ ] **Step 3:** Implement; turn the four route groups into `Feature` values built in `main.go` and passed in one list; `httpServer.RegisterOnShutdown(func() { server.EndStreams(features) })`.
- [ ] **Step 4:** Run `make lint && make test-go`. Expected: pass; the 29 `server.New` test calls now pass a list.
- [ ] **Step 5:** Stop and show the user the change.

### Task 7: `llmtools`: tools registered in `init`, built at startup, run by chat

**Files:**
- Create: `internal/llmtools/llmtools.go`, `llmtools_test.go`.
- Modify: `internal/chat/tools.go` (registry → `llmtools`), `tools_*.go` (each spec becomes an `llmtools.Tool` built by a builder registered in `init`), `service.go` (`NewService` takes `[]llmtools.Tool`), `cmd/vibe-training/main.go`.

**Interfaces:**
- Produces:
  - `type Env struct { DB *db.DB; Config config.Config; Now func() time.Time }`.
  - `type Tool struct { Spec llmconnector.Tool; Run func(ctx context.Context, chatID int64, arguments string) (any, error) }`.
  - `type Builder func(env Env, model llmconnector.Model, garmin garminconnector.Garmin) []Tool`.
  - `func Register(builder Builder)`; `func Build(env Env, model llmconnector.Model, garmin garminconnector.Garmin) []Tool`.
  - The tool error type (`toolError`, codes, `failed`) moves here as `llmtools.Error`, `llmtools.Failed(code, format, args...)`, and the code constants, so every feature's tools return the same errors.
- `list_activities`' description no longer lists stored types and reads no database (P3).

- [ ] **Step 1: Failing tests** in `llmtools_test.go`:
  - `TestBuildRunsEveryRegisteredBuilder`: register two builders; `Build` returns their tools in registration order and passes the same env, model and garmin to both.
  - `TestBuildWithNothingRegistered`: returns an empty list.
- [ ] **Step 2:** Run `go test ./internal/llmtools/`. Expected: FAIL.
- [ ] **Step 3:** Implement; chat registers its tools in `init` and runs the list it is given; an unknown tool name still returns the `unknown_tool` error to the model.
- [ ] **Step 4:** Update `TestToolDescriptions`-style tests for the fixed `list_activities` text.
- [ ] **Step 5:** Run `make lint && make test-go`. Expected: pass.
- [ ] **Step 6:** Stop and show the user the change.

### Task 8: `errorlog` owns the `errors` table

**Files:**
- Create: `internal/errorlog/errorlog.go`, `errorlog_test.go` (from `internal/db/errors.go`, `errors_test.go`).
- Modify: `internal/db/aboutme.go`, `chats.go` (in-transaction error inserts), `internal/chat/turn.go`, `internal/search/embedder.go`, `internal/garminsync/record.go`.

**Interfaces:**
- Produces: `type Error struct` (was `db.Error`); `type Querier interface { QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row; QueryContext(...) (*sql.Rows, error) }` (both `*sql.DB` and `*sql.Tx` satisfy it); `func Add(ctx context.Context, querier Querier, record Error) (int64, error)`; `func Recent(ctx context.Context, querier Querier, errorType string, limit int) ([]Error, error)` (was `Errors`).
- `errorlog` imports no feature and not `db` (code still in `db` calls it, so importing `db` would be a cycle).

- [ ] **Step 1: Failing test** `TestAddInTransactionRollsBack`: inside `database.InTx`, `Add` an error, then return an error from the work function; assert `Recent` returns nothing.
- [ ] **Step 2:** Run `go test ./internal/errorlog/`. Expected: FAIL.
- [ ] **Step 3:** Move the code; callers use `errorlog.Add(ctx, database.SQL(), …)` or `errorlog.Add(ctx, tx, …)`.
- [ ] **Step 4:** Run `make lint && make test-go`. Expected: pass.
- [ ] **Step 5:** Stop and show the user the change.

### Task 9: `garminsync` becomes a feature

**Files:**
- Create: `internal/garminsync/feature.go` (`Start`, `Routes`, `Shutdown`), `routes.go` + `routes_test.go` (from `internal/server/data.go`, `data_test.go`), `queries.go` (or one file per table, from `internal/db/activities.go`, `activityquery.go`, `health.go`, `splits.go`, `progress.go`, `synclog.go`, `syncs.go`) with their tests, `tools.go` + `tools_test.go` (from `internal/chat/tools_activities.go`, `tools_health.go` and tests).
- Delete: those files from `internal/db`, `internal/server/data.go`, `internal/chat/tools_activities.go`, `tools_health.go`.
- Modify: `cmd/vibe-training/main.go`.

**Interfaces:**
- Consumes: `llmtools.Env`, `llmtools.Register`, `server.Feature`, `server` helpers, `garminconnector.Garmin`, `errorlog.Add`.
- Produces: `func Start(env llmtools.Env, model llmconnector.Model, garmin garminconnector.Garmin) *Feature`; `(*Feature).Routes()` (today's `/api/data/...` routes); `(*Feature).Shutdown()` (stops the worker, waits); `(*Feature).Status(ctx context.Context) Status` (chat uses `LastSyncID`, `LastSyncDone`, O2). A nil `garmin` means "not connected", as today.
- Route tests call the handlers from `Routes()` directly with `httptest`, no server and no login (P6).

- [ ] **Step 1:** Move the query files and their tests; run `go test ./internal/garminsync/`. Expected: pass.
- [ ] **Step 2:** Move the routes; rewrite `data_test.go` cases to call `feature.Routes()["GET /api/data/status"]` etc. directly; run them. Expected: pass.
- [ ] **Step 3:** Move the activity and health tools into `tools.go` with an `init` that calls `llmtools.Register`; move their tests.
- [ ] **Step 4:** `main.go` calls `garminsync.Start(env, model, garmin)` and puts it in the feature list.
- [ ] **Step 5:** Run `make lint && make test-go`. Expected: pass.
- [ ] **Step 6:** Stop and show the user the change.

### Task 10: `memories` becomes a feature

**Files:**
- Move: `internal/memory/` → `internal/memories/`; `check.go` → `validate.go` (same three functions), `splitter.go`.
- Create: `internal/memories/feature.go`, `routes.go` + `routes_test.go` (from `internal/server/memory.go`, `memory_test.go`), queries (from `internal/db/aboutme.go`, `memories.go`) with tests, `tools.go` + tests (from `internal/chat/tools_memory.go`, `remember`, `forget`, `get_about_me_history`).
- Delete: `LiveMemory` and the memory route group from `internal/server`.

**Interfaces:**
- Consumes: `errorlog.Add` (split errors in the split's transaction), the piece inserts still in `db` (until Task 12).
- Produces: `type Waker interface { Wake() }`; `func Start(env llmtools.Env, model llmconnector.Model, garmin garminconnector.Garmin, waker Waker) *Feature`; `Routes()`, `Shutdown()` (stops the split worker); `type Change struct` (was `db.MemoryChange`), returned by `remember` and `forget` in their tool result as `ToolResult{Text any; Change Change}` so chat can save it (P2).
- `main.go` passes the current embedder as the waker until Task 12.

- [ ] **Step 1:** Move package, rename `check.go` → `validate.go`; run `go test ./internal/memories/`. Expected: pass.
- [ ] **Step 2:** Move queries and routes; rewrite route tests to call handlers directly.
- [ ] **Step 3:** Move the three tools into `tools.go` with `init` registration.
- [ ] **Step 4:** Run `make lint && make test-go`. Expected: pass.
- [ ] **Step 5:** Stop and show the user the change.

### Task 11: `chat` becomes `chats`, a feature

**Files:**
- Move: `internal/chat/` → `internal/chats/`; `hub.go` → `stream.go` together with `internal/server/chats_stream.go`; `internal/server/chats.go` → `routes.go`; `internal/db/chats.go` → `data.go` (with `AddMessageWithMemory` and the memory-writing SQL, P2 exception, with a comment pointing at `docs/future-issues.md`); `get_chat` → `tools.go`. Tests move along.
- Delete: `LiveChats`, the chat route group, `newChats` glue in `main.go`.

**Interfaces:**
- Consumes: `memories.Change`, `memories.ToolResult`, `garminsync.Status`, `errorlog.Add`, `llmtools.Tool`.
- Produces: `type Waker interface { Wake() }`; `type SyncState interface { Status(ctx context.Context) garminsync.Status }`; `func Start(env llmtools.Env, model llmconnector.Model, garmin garminconnector.Garmin, waker Waker, sync SyncState, tools []llmtools.Tool) *Feature`; `Routes()`, `EndStreams()` (implements `server.StreamEnder`), `Shutdown()` (waits for running turns).
- A tool result of type `memories.ToolResult` makes chat save the tool row and the change in one transaction (`AddMessageWithMemory`); any other result is saved as today.

- [ ] **Step 1: Failing test** `TestRememberSavesRowAndChangeTogether`: a fake model calls `remember`; the memory insert fails (bad key forced through a test hook); assert no tool row and no memory row are saved.
- [ ] **Step 2:** Move package and files; run `go test ./internal/chats/`. Expected: the new test passes once moved code is wired; all moved tests pass.
- [ ] **Step 3:** Route and stream tests call handlers directly (stream helpers `sseWriter`, `openStream` move to `chats` tests).
- [ ] **Step 4:** Run `make lint && make test-go`. Expected: pass.
- [ ] **Step 5:** Stop and show the user the change.

### Task 12: `history` owns documents, the embedder, the waker and the status route

**Files:**
- Create: `internal/history/` from `internal/search/embedder.go` (+ tests), the document queries of `internal/db/documents.go` except `SearchCandidates` (+ tests), `internal/server/search.go` → `routes.go` (+ tests), `waker.go`.
- Modify: `internal/chats/data.go`, `internal/memories` queries (call `history.Add`), `cmd/vibe-training/main.go`.

**Interfaces:**
- Produces: `type Waker struct`; `func NewWaker() *Waker`; `func (waker *Waker) Wake()` (one-slot signal, never blocks); `func Start(env llmtools.Env, model llmconnector.Model, garmin garminconnector.Garmin, waker *Waker) *Feature` (listens on the waker, wakes itself once at start); `Routes()` with `GET /api/history/status`; `Shutdown()`; `type Piece struct` (was `db.Document`); `func Add(ctx context.Context, tx *sql.Tx, piece Piece) error`; the message and archive piece helpers chat and memories need.
- `main.go`: `waker := history.NewWaker()` passed to `history.Start`, `memories.Start`, `chats.Start` (P5).

- [ ] **Step 1: Failing tests:**
  - `TestWakeNeverBlocks`: call `Wake()` three times with nobody listening; returns at once.
  - `TestAddRollsBackWithCaller`: `Add` inside `InTx`, then fail the work function; no `documents` row.
  - `TestStatusRoute`: `Routes()["GET /api/history/status"]` answers today's JSON.
- [ ] **Step 2:** Run `go test ./internal/history/`. Expected: FAIL.
- [ ] **Step 3:** Move the code; chats and memories call `history.Add` in their transactions.
- [ ] **Step 4:** Run `make lint && make test-go`. Expected: pass.
- [ ] **Step 5:** Stop and show the user the change.

### Task 13: `search` holds `search_past`

**Files:**
- Create: `internal/search/tools.go` (from `internal/chats/tools_search.go` after Task 11), keep `vector.go`; queries `SearchCandidates` (joins `messages`) from `internal/db/documents.go`; tests move along.
- Delete: `internal/search/embedder.go` (moved in Task 12).

**Interfaces:**
- Consumes: `llmtools.Register`; `model.Embed` with `env.Config.EmbeddingModel`; `history.Piece` columns read in its own SQL.
- Produces: nothing exported besides what tests need; `search` is not in the server list (D4).

- [ ] **Step 1:** Move the tool and its tests; run `go test ./internal/search/`. Expected: pass.
- [ ] **Step 2:** Run `make lint && make test-go`. Expected: pass.
- [ ] **Step 3:** Stop and show the user the change.

### Task 14: lean `main.go`

**Files:**
- Modify: `cmd/vibe-training/main.go`; Create: `cmd/vibe-training/main_test.go`.

**Interfaces:**
- Consumes: every `Start`, `llmtools.Build`, `server.New`, `server.EndStreams`.
- `main.go` builds: config, database, `env := llmtools.Env{DB: database, Config: cfg, Now: time.Now}`, the model client, the Garmin client (nil without a key), the waker, each feature, the tools, the feature list, the HTTP server; on shutdown: stop HTTP, end streams, shut down chats, memories, history, garminsync, close the database. No glue types left (`newHTTPServer` takes no per-service arguments).
- `internal/db` now holds only open, migrations, the Go migration and the generic helpers.

- [ ] **Step 1: Failing tests:**
  - `TestBuiltToolsHaveEveryName`: `llmtools.Build` in a test that imports the same feature packages as `main.go` returns exactly the tool names of today (list them from `internal/chats` before the change).
  - `TestShutdownOrder`: run the app on a random free port (not 8080) with a fake model; start a turn; cancel the context; assert the turn's reply is saved and the database closed last (no "database is closed" error logged).
- [ ] **Step 2:** Run `go test ./cmd/vibe-training/`. Expected: FAIL.
- [ ] **Step 3:** Rewrite `main.go`.
- [ ] **Step 4:** Run `make lint && make test-go`; run `make run`, log in at http://localhost:47813, start a chat, open the data page and the memory page.
- [ ] **Step 5:** Stop and show the user the change.

### Task 15: comments and docs

**Files:**
- Modify: the 38 "(decision N)" comments in Go code (replace each with the explanation itself, Q10); `CLAUDE.md` (project layout), `README.md`, `docs/architecture-map.md` (packages, `/api/history/status`), `docs/guidelines/go.md` (layout section: one package per feature, how to add one).

- [ ] **Step 1:** `grep -rnE "\((decision|D|N) ?[0-9]+\)|decision [0-9]+" --include=*.go internal cmd` returns nothing.
- [ ] **Step 2:** `grep -rn "time.Now()" internal --include=*.go | grep -v _test` returns nothing (Review Focus 5).
- [ ] **Step 3:** Docs say how to add a feature: create the package with `Start`, `Routes`, `tools.go`; add one line to the list in `main.go`.
- [ ] **Step 4:** Run `make lint && make test`. Expected: pass.
- [ ] **Step 5:** `/code-review high` on the whole branch; fix and re-review, at most 3 rounds.
- [ ] **Step 6:** Stop and show the user the result.

---

## Calls I made (not decided by you; check them)

- **Task order** above, chosen so the build stays green after every task and import cycles never appear (for example `errorlog` before the features, `history` after `chats` and `memories`).
- **`llmconnector.Model`**: one interface with all three methods, so every feature takes the same client type; test fakes implement all three.
- **`db.DB` methods** `SQL()`, `Location()`, `InTx` and the exported helpers, so feature queries can live outside `db`.
- **`server.StreamEnder` and `server.EndStreams`** as the one shutdown section for streams.
- **`errorlog.Querier`** instead of importing `db`, to avoid an import cycle while queries still live in `db`.
- **Small interfaces where used** (`memories.Waker`, `chats.Waker`, `chats.SyncState`), so `main.go` can pass the embedder as the waker until Task 12.
- **`memories.ToolResult`** as the way chat recognises a memory change (P2).
- **Interim `Feature` values inside `server`** (Task 6) until each feature moves out.
- **`auth` writes its own JSON** (three small answers) instead of using `server` helpers: `server` imports `auth`, so `auth` importing `server` would be an import cycle.
- **Test names and test cases** listed in each task.
