# Refactor design: one package per feature

Status: approved (2026-12-13). Decisions are numbered as in
`docs/designs/2026-12-13-refactor-findings.md` (the full record with the
reasons); the questions behind them are in the other
`docs/designs/2026-12-13-*-questions.md` files and
`docs/designs/2026-12-13-actions-and-data.md`.

## Why

Adding a feature today means editing code that has nothing to do with it: a
new service changes `main.go`, `newHTTPServer`, `server.New` and about 30 test
calls. Code is split by kind (`server` for every route, `store` for every
query, `chat` for every tool), so each feature is spread over three or four
packages, joined by glue structs (`LiveChats`, `LiveMemory`).

## Goals

- A feature is one package holding its routes, queries, LLM tools, live
  stream and background worker.
- Adding a feature takes one entry in one hand-written list, and changes no
  existing test. The convention is documented.
- `main.go` is lean: it opens the database, starts each feature with very few
  parameters, and serves.
- No glue code between features and the server.

## Non-goals

- The broadcast service (decisions 7 and 8): the next step after this
  refactor, not part of it.
- Rethinking action lines (tracked in `docs/future-issues.md`).
- Fixing whole-batch embedding failures (tracked in `docs/future-issues.md`).
- Decision 9 (an embedding round runs until nothing is pending): part of the
  broadcast step (O4).
- Removing the waker: until broadcast lands, `chats` and `memories` call
  `history` directly to wake the embedder (O3).
- Keeping routes and answers unchanged: what the user sees may change; routes
  can change (D6). The web app is updated to match.

## Constraints

- One SQLite file; tests open a real database and run every migration.
- Go 1.27; no dependency-injection library, no code generation (decision 4).
- Long constructors are fine in Go (decision 11); the aim is few parameters
  at the call site in `main.go`.

## Approaches considered

From the route-setup research (Mat Ryer's `addRoutes`, Mattermost's
`api.InitX()` list, stdlib `pprof` `init`, Uber Fx, Google Wire, Encore):

- **One parameter per service** (today, and Mat Ryer's style): explicit and
  type safe, but every new feature changes `server.New` and every test call.
- **DI framework or code generation** (Fx, Wire, Encore): no hand wiring, but
  a new tool to learn and magic between the reader and the code.
- **Hand-written list of features, all the same shape** (picked, decision 4):
  one line per feature, plain Go, tests build the server with only the
  feature they test.
- For LLM tools, registration in `init` (like `pprof`) with a builder run at
  startup (picked, F1 and F4 option A), over passing an env on every call,
  package variables, or registering in `Start`.

## Target layout

| Package | Holds | Tables it writes |
|---|---|---|
| `cmd/vibe-training` | `main.go`: config, database, start features, serve, shut down. One run mode, no argument check. | — |
| `cmd/hash-password` | the password hash program (was the `hash-password` mode of `main.go`) | — |
| `internal/config` | as today; the env a feature reads its settings from | — |
| `internal/db` | was `store`: open, migrations folder, generic helpers | — |
| `internal/server` | `server.New(list)`, login wrapping, `/healthz`, `/api/` catch-all, `webapp.go`, `helpers.go` (`writeJSON`, `writeError`, body limits) | — |
| `internal/llmconnector` | was `internal/llm`: the model client, `Client` with `Chat`, `Embed`, `ForceTool` | — |
| `internal/garminconnector` | the Garmin API client: the `Garmin` interface, `NewGarmin` and `RequestCounter` (was `garminsync/garmin.go`); `garminsync` reads the request count from the client | — |
| `internal/llmtools` | the shared tool structure, `Register` (called in `init`), the startup build | — |
| `internal/formatters` | units (km, pace) and action lines | — |
| `internal/auth` | session, password, limiter; login, logout, `/api/me` in `login.go` | — |
| `internal/errorlog` | the `errors` table: add (in the caller's transaction) | `errors` |
| `internal/chats` | chat routes, turns, prompt, live stream (`stream.go`), its `tools.go` (`get_chat`) | `chats`, `messages` |
| `internal/memories` | about-me and entry routes, split worker, `validate.go`, its `tools.go` (`remember`, `forget`, `get_about_me_history`) | `about_me`, `memories`, `memory_archive` |
| `internal/history` | `history.Add` (in the caller's transaction), embedding worker, `GET /api/history/status` | `documents` |
| `internal/search` | `search_past` in its `tools.go`; no routes | — |
| `internal/garminsync` | sync worker, data routes, its `tools.go` (activity and health tools) | `activities`, `splits`, `health_days`, `refused_kinds`, `sync_progress`, `sync_failures`, `sync_log`, `syncs` |

The package is `errorlog`, not `errors`, so it doesn't hide the standard
`errors` package; the table keeps its name, `errors`.

## Rules between features

- **Writes through the owner, reads may join** (decision 10). A feature writes
  another feature's table only through that feature's functions; its own SQL
  may join any table (chat joins `errors`; `search_past` joins `messages`).
  Tests run the real migrations, so a broken join fails a test.
- **All or nothing across owners.** A message or memory change and its
  document are saved in one transaction: `history.Add` takes the caller's
  transaction. The same for a message or split and its error, through
  `errorlog`.
- **Chat and the sync state.** Chat needs `LastSyncID` and `LastSyncDone`
  (saved on each message; "fresh" in the prompt). Both come from the `syncs`
  table. `chats` gets them from the running `garminsync` feature, passed to
  `chats.Start` as a parameter (O2, 2026-12-14).
- **Memory tool changes.** `remember` and `forget` live in `memories` and
  return the change. Chat saves the tool row and the change in one
  transaction, as today; the SQL that writes `memories`, `memory_archive`
  and the documents for it sits in chat's own data file. This is a known
  exception to "writes go through the owner", tracked in
  `docs/future-issues.md` (plan question P2, 2026-12-14).
- Import direction: `chats` imports `garminsync` and `memories`; `chats` and `memories`
  import `history` and `errorlog`;
  `search` imports `history`; `garminsync` imports `errorlog`. `history` and
  `errorlog` import no feature. Every feature may import `server` (helpers),
  `db`, `llmconnector`, `garminconnector`, `llmtools`, `config`, `formatters`; `server` imports no
  feature.

## How a feature plugs in

- **Auth.** `auth` is kept separate from the feature list: its login and
  logout routes stay open, and `/api/me` is behind the login check (O1).
- **Routes.** A feature hands the server `"METHOD /path"` → handler pairs.
  `main.go` builds one list of features that have routes and passes it to
  `server.New`. The server wraps every route in the login check. Features
  without routes (`errorlog`, `search`) are not in the list (D4).
- **Tools.** Each feature's `tools.go` calls `llmtools.Register` in `init`
  with a builder. After the database opens, one call builds every tool from
  the env and hands them to chat. Chat runs the tools it is given and imports
  no feature (decision 1, F4).
- **Env.** Every feature starts the same way: `Start(env, llmClient,
  garmin)`. The env holds the database, the config (model names, time zone)
  and the clock: `time.Now` in the app, a fixed time in tests (F2, F5).
  `llmClient` is the model client and `garmin` the Garmin API client, built
  once in `main.go`; tests pass fakes (P4, 2026-12-14). The tool builder
  registered in `init` gets the same three: `llmtools.Build(env, llmClient,
  garmin)` (2026-12-14).
- **Waker (temporary).** Until broadcast lands, `main.go` creates the
  embedder's waker (`history.NewWaker()`) and passes it as a 4th parameter
  to `history.Start`, `chats.Start` and `memories.Start` (P5, 2026-12-14).
- **Streams.** A feature with a live stream exports it; the server has one
  section that ends every stream on shutdown (decision 6).
- **Workers.** A feature with a background job (sync, split, embedding)
  starts it in `Start` and stops it on shutdown.
- **Tests.** Split by concern (decision 15, P6): server tests use a fake
  feature to test login, routing, 404 and the open routes; a feature's tests
  call its handlers directly, with no server and no login.

**Sketch, approved (2026-12-13)** — the Go shape of the design:

```go
// internal/server
type Feature interface {
    Routes() map[string]http.HandlerFunc // "METHOD /path" → handler
}
func New(cfg config.Config, files fs.FS, features []Feature) http.Handler

// internal/llmtools
type Env struct { DB *db.DB; Config config.Config; Now func() time.Time }
type Tool struct { Spec llm.Tool; Run func(ctx context.Context, chatID int64, args string) (any, error) }
func Register(build func(Env) []Tool) // called from each feature's init
func Build(env Env) []Tool            // called once in main.go

// cmd/vibe-training/main.go
env := llmtools.Env{DB: database, Config: cfg, Now: time.Now}
garmin := garminsync.Start(env)
memory := memories.Start(env)
hist := history.Start(env)
chat := chats.Start(env, llmtools.Build(env))
handler := server.New(cfg, web.Dist, []server.Feature{garmin, memory, hist, chat})
```

## Other changes in this refactor

- `memory/check.go` → `memories/validate.go`, same three functions (Q9).
- Every "(decision N)" comment (38) is replaced by the explanation itself
  (Q10).
- `hash-password` → `cmd/hash-password/`; README line 52 changes to
  `go run ./cmd/hash-password` (Q7b).
- Search status path → `/api/history/status` (D5b).

## Left to the builder

Nothing. The step order goes in the implementation plan, which you approve
before any code changes.
