# Refactor: findings and decisions

A running list of what feels wrong in the code, gathered before we design the
refactor, and the decisions taken in the brainstorm.

## Goal so far (your words)

Adding a feature shouldn't mean editing code that has nothing to do with it.
Today the server isn't extensible: a new service means 32 test edits.

Picture: a framework-like layout. A new API is its own package, plugged into
the server with very little code moved or changed.

Code should be split by feature: one feature package holds everything that
feature needs (its routes, SQL and LLM tools), not one package per kind of
code (`server` for all routes, `store` for all SQL, `chat` for all tools).

Plugging in a new feature may take one line somewhere, but the code must make
it clear that this is the convention.

## Decided so far

1. **Every feature has its own LLM tools.** One shared file holds the tool
   structure (how a tool is described and run). Each feature package has its
   own `tools.go` with the tools it adds. Chat runs the tools it is given and
   doesn't import the features. (2026-12-13)
2. **One shared migrations folder, queries per feature.** A small `db` package
   opens the database and runs every migration in one numbered list. Each
   feature has its own queries for its own tables. A new feature adds its SQL
   file to the shared folder and its queries to its own package. (2026-12-13)
3. **`spa` is renamed `webapp`.** `internal/server/spa.go` becomes
   `webapp.go`, `spa_test.go` becomes `webapp_test.go`, and `spaHandler`
   becomes `webappHandler`. Done 2026-12-13. The stage 1 plan
   keeps the old name, because it records what was built then. (2026-12-13)
4. **Features are plugged into the server with a hand-written list.** Adding a
   feature adds one entry to that list. No dependency-injection library, no
   code generation. From `docs/designs/2026-12-13-server-plugin-questions.md`:
   - Every feature looks the same to the server: it exports the same things
     (Q1).
   - A feature hands the server `"METHOD /path"` → handler pairs, as today
     (Q2).
   - The convention is documented (Q4).
   - Shared handler helpers (`writeJSON`, `writeError`, body limits) go in a
     helper package (Q6).
   - The server wraps every feature route in the login check; features
     never call it (Q3). The open routes (`/healthz`, login, logout) and the
     catch-all for unknown `/api/` paths stay in the server.
   - Features reach `server.New` as one parameter: a list of features, all
     the same type. Adding a feature adds an entry to the list; `server.New`
     doesn't change (Q1).
   - ~~A test of one feature builds the server with a list holding only that
     feature, and logs in first (Q5).~~ Replaced by decision 15 (P6): tests
     split by concern. A new feature changes no existing test.
   (2026-12-13)
5. **No glue code.** No adapter structs like `LiveChats` and `LiveMemory` that
   join a feature package and `store` behind a server interface. A feature
   package serves its own routes from its own code. (2026-12-13)
6. **Streams: each feature exports its own, the server imports them all in one
   section.** A feature package that has a live stream (today only chat:
   `GET /api/chats/{id}/stream`) exports it. The server has one section where
   the streams from every package are brought in. Its job: end every open
   stream on shutdown, so shutdown doesn't wait for pages to leave. It is
   built for several streams, even though chat has the only one today (risk
   of setup "for later" noted and accepted). (2026-12-13)
7. **No waker.** `chat.Waker` goes away. Chat and memory publish their events
   to the broadcast service (decision 8) without knowing who listens; search
   registers itself as a listener for the events it cares about. Search still
   wakes itself once at startup to pick up leftovers. (2026-12-13)
8. **One broadcast and listening service** for every event in the app: the
   chat hub (live chat events to open streams), the search waker ("new text to
   embed") and the shutdown signal (end every open stream), plus events added
   later. Events have a type; a listener registers for one or more types with
   one filter function over the payload (for example, a chat stream keeps only its own
   chat's events, search keeps all). From the answers in
   `docs/designs/2026-12-13-broadcast-questions.md`:
   - Payload: generic, its type set by the feature that sends the event,
     tied to the event type (Q2).
   - Every event keeps its order (Q4).
   - Catching up on missed events is each feature's own job for now (Q5).
   - A sender never waits for a listener (Q6).
   - It lives in a new package, `broadcast` (Q7).
   - A listener that can't keep up (Q3): a chat stream is dropped after 64
     queued events, as today. Search listens for one signal event, "new
     things to search"; on each signal it starts an embedding round, and
     skips it if a round is already running. Shutdown: deferred until there
     is a stream other than chat's; decide then.
   (2026-12-13)
9. **An embedding round runs until nothing is pending.** Today
   `embedPending` counts the pending pieces when it starts and stops after
   that many, so text saved during a round waits for the next wake. It will
   keep going until no piece is pending, so a skipped signal loses nothing
   (decision 8, Q3). A failed embedding call is retried up to 3
   times; then the whole batch fails and is recorded as an error, which ends
   the round. Shape: your sketch in
   `docs/designs/2026-12-13-embedding-round-code.md` (ask the database again
   after each batch, stop at 0 pieces). Accepted gap: a piece written, and its
   signal skipped, in the milliseconds between the last "0 pieces" and
   `running` going false waits for the next signal or restart. Tracked in
   `docs/future-issues.md`. (2026-12-13)

10. **Feature packages.** From `docs/designs/2026-12-13-actions-and-data.md`
    (every action assigned to a file there) and Q1 in
    `docs/designs/2026-12-13-feature-list-questions.md`:
    - `chats`: chat list, start, send, turns, the live stream and its
      shutdown, the system prompt. The stream stays in the same package; it
      is too tightly connected to chat to split (A1).
    - `memories`: one feature with two endpoint groups, about-me (save,
      versions, split) and entries (edit, delete, `remember`, `forget`), plus
      entry validation (`validate.go`) (A2).
    - `history`: records the chat history; owns the `documents` table,
      `history.Add`, the background embedding of pieces and the status route
      (`/api/search/status`) (A3, changed 2026-12-13).
    - `search`: searches over the history (`search_past`); imports
      `history` and joins `messages` in its SQL (D7). Split from `history` so `history` never imports
      chat (2026-12-13).
    - `garminsync`: sync, stop, fetch year, status, activity and split
      routes, activity and health tools.
    - `auth`: login, logout and `/api/me` in `auth/login.go`, beside the
      session, password and limiter code.
    - Stay in `server`: `/healthz` and serving the React files (`webapp.go`).
    - Shared: `config`, `llm` (client renamed, see Q1), `formatters/`
      (units and action lines; action lines to be rethought, tracked in
      `docs/future-issues.md`).
    - One `tools.go` per feature; decision 1 holds (A4).
    - `store` is renamed `db`. It holds the tables (migrations) and generic
      database code; each feature has its own queries (A5, A8).
    - Whether broadcast is a feature is decided later (A6).
    - Writes go through the owner, reads may join: a feature writes another
      feature's table only through that feature's functions, but its own
      queries may join any table (for example chat joins `errors` for the
      error under a reply). A table change is a migration, and tests run
      the real migrations, so a broken join fails a test (2026-12-13).
    - A feature writes another feature's table through that feature's
      functions: chat calls `history.Add` to create a document, instead of
      writing `documents` itself. `history` owns the `documents` table;
      chat talks to `history`.
    - Controllers move into their feature: `server/auth.go` goes to `auth`
      (feature list Q4).
    - Every "(decision N)" comment in the Go code (38 of them) is replaced
      by the explanation itself, so comments don't go stale (feature list
      Q10).
    - `hash-password` is its own program in `cmd/hash-password/`; `main.go`
      checks no arguments and has one run mode (feature list Q7b).
    - `llm.Client` stays one type with `Chat`, `Embed` and `ForceTool`
      (feature list Q8b).
    - `memory/check.go` becomes `memories/validate.go`, keeping three
      functions (`OneLine`, `CheckEntry`, `CheckReason`) (feature list Q9).
    - Table queries by feature (feature list Q6): `chats`, `messages` →
      `chats`; `about_me`, `memories`, `memory_archive` → `memories`;
      `activities`, `splits`, `health_days`, `refused_kinds`,
      `sync_progress`, `sync_failures`, `sync_log`, `syncs` → `garminsync`;
      `documents` → `history`; `errors` → a new feature, `errorlog` (named so it
      doesn't hide Go's `errors` package) (2026-12-13).
    - A message or memory change and its document stay all or nothing:
      `history.Add` takes the caller's transaction (2026-12-13).
    - The same holds for errors: a message or about-me split and its error
      are saved together, through an `errorlog` function that takes the
      caller's transaction (2026-12-13).
    (2026-12-13)

11. **Constructors and `main.go`.** Long constructors stay (open questions
    Q1). `main.go` still opens the database and builds each feature, but
    stays lean: as little package detail as possible goes into the
    constructors (open questions Q2). (2026-12-13)

12. **Process and branch.** A design doc and step-by-step implementation
    plan come next (open questions Q3). The refactor is done on the branch
    `unsloppify-attempt`, which also carries the uncommitted
    `go-lint-rules` work (open questions Q4). (2026-12-13)

13. **Feature shape and remaining names** (from
    `docs/designs/2026-12-13-refactor-design-questions.md`):
    - A feature exports its routes, tools, stream and worker. Everything is
      built inside the feature; `main.go` does as little as possible, with
      calls like `thing.Start(...)` taking very few parameters (D1).
    - Tools: a new package, `llmtools`, where every feature registers its
      tools; it also holds the shared tool structure (D2, D3, F6).
    - Each feature registers its tools itself in Go's `init`, the way
      `net/http/pprof` adds its routes (F1).
    - Tools reach the database through a builder: each feature's `init`
      registers a function that builds its tools from an env (database,
      config, clock); at startup, after the database opens, one call builds
      every feature's tools and hands them to chat (F4, option A).
    - The clock is a field of the env handed to `Start`: `time.Now` in the
      app, a fixed time in tests. No separate clock parameter (F5, option B).
    - A feature's `Start` takes the database and the config (the "env" the
      package reads its Garmin key, model names and time zone from) (F2).
    - The feature list is built in `main.go` and handed to `server.New`;
      `server` imports no feature (F3).
    - Features without routes are not in the server's list (D4). `search`
      has no route: `search_past` is a tool, and the status route belongs to
      `history`.
    - Handler helpers (`writeJSON`, `writeError`, body limits) go in
      `internal/server/helpers.go` (D5a).
    - The search status path becomes `/api/history/status` (D5b).
    - `formatters` is the name (D5c).
    - What the user sees may change during the refactor; routes can change
      (D6).
    - Broadcast (decisions 7 and 8) is the next step after this refactor,
      not part of it (D6).
    - `search` doesn't import `chats`; `search_past` joins `messages` in its
      own SQL (D7).
    (2026-12-13)

14. **From the design draft** (`docs/designs/2026-12-13-refactor-design.md`):
    - `auth` stays separate from the feature list, so login and logout stay
      open (O1).
    - Until broadcast lands, `chats` and `memories` call `history` directly
      to wake the embedder; broadcast replaces that later (O3).
    - `chats` gets the last sync's id and "done" flag from the running
      `garminsync` feature, passed to `chats.Start` as a parameter (O2,
      2026-12-14).
    - A `remember`/`forget` change is saved with its tool row in chat's
      transaction, as today, by SQL in chat's own data file: a known
      exception to "writes go through the owner", tracked in
      `docs/future-issues.md` (plan question P2, 2026-12-14).
    - Decision 9 (embedding round until nothing is pending) is done in the
      broadcast step, not this refactor (O4).
    (2026-12-13)

15. **From the plan questions** (`docs/designs/2026-12-13-refactor-plan-questions.md`):
    - The order of tools the model sees doesn't matter (P1).
    - A tool description is built once at startup, without reading the
      database; `list_activities` no longer lists the stored types (P3).
    - External services are passed to every feature the same way:
      `<feature>.Start(env, llmClient, garmin)`, where `llmClient` is the
      model client (`llm.Client`) and `garmin` the Garmin API client; tests
      pass fakes (P4, 2026-12-14).
    - The two outside clients get their own packages, so `llmtools` can
      name their types without an import cycle: `internal/llmconnector`
      (was `internal/llm`) and `internal/garminconnector` (the `Garmin`
      interface, `NewGarmin` and `RequestCounter`, from
      `garminsync/garmin.go`). The client counts its own requests and
      `garminsync` reads the count from the client it is given (2026-12-14;
      first answer, counter stays in `garminsync`, replaced).
    - The tool builder registered in `init` gets the same three:
      `llmtools.Register(func(env, llmClient, garmin) []Tool)` and
      `llmtools.Build(env, llmClient, garmin)` (2026-12-14).
    - Until broadcast lands, `main.go` creates the embedder's waker
      (`history.NewWaker()`, a one-slot signal) and passes it as a 4th
      parameter to `history.Start` (which listens), `chats.Start` and
      `memories.Start` (which call `Wake`). Temporary; broadcast replaces it
      (P5, 2026-12-14).
    - The lint work stays uncommitted in the refactor branch (P7).
    - Tests are split by concern (P6, replaces decision 4's Q5 test rule):
      server tests use a fake feature for login, routing, 404 and the open
      routes; feature tests call their handlers directly, with no server and
      no login. No shared test helper package.
    (2026-12-14)

## Your findings

<!-- Add a line per thing that bothers you: file or function, and what's wrong. -->

- **Severe gap: one bad piece fails a whole embedding batch**
  (`internal/search/embedder.go`, `embedBatch`). Up to 100 pieces go in one
  call, and the API fails the call as a whole. One text the provider rejects
  fails all 100, they are all retried together every time, and the `errors`
  row points at the first piece, not the bad one.
  **Decided:** keep failing the whole batch for now; we don't know yet how
  batches fail in practice. When the first real batch failure happens, we
  inspect it and decide then. Tracked in `docs/future-issues.md`. (2026-12-13)
- **Service names don't match** (`cmd/vibe-training/main.go:161`). `newHTTPServer`
  takes `memories server.MemoryService` (an interface) but
  `chats *server.LiveChats` (a struct). Interfaces are named `ChatService`,
  `MemoryService`, `DataSource` and `SearchStatusSource`; the real structs are
  `LiveChats` and `LiveMemory`.

## Claude's findings (proposals, not decided)

1. **`server.New` takes every service as an argument** (`internal/server/server.go:16`).
   A new area changes `main.go`, `newHTTPServer`, `server.New` and 29 test calls.
2. **One route map for every area** (`internal/server/server.go`, about line 33).
   Data, chat, memory and search routes all sit in one map, so every area edits
   the same block.
3. **Long positional constructors.** `chat.NewService`, `chat.NewTools` and
   `garminsync.New` take 6 to 10 arguments in a fixed order. `db`, `location`
   and `now` repeat in almost all of them, so a new need changes every caller
   and its tests.
4. **`main.go` wires everything by hand** in one long function
   (`cmd/vibe-training/main.go`).
