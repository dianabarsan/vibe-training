# Decision log

Every decision Claude makes while working, one line each, newest at the
bottom. These are Claude's calls, not agreed with the owner unless a line
says so. Each line says what was decided, why, and what it costs if wrong.
Decisions the owner made are recorded in the design and findings docs.

## Refactor: one package per feature (plan `docs/plans/2026-12-14-refactor-features.md`)

Copied from the plan's working ledger, 2026-12-16.

- Setup: no new worktree — user chose branch unsloppify-attempt in place (decision 12) — cost: none.
- Setup: stop after every task to show the user — user rule (refactor one step at a time) overrides executing-plans' continuous run — cost: slower.
- Setup: no commits — user commits only when asked; BASE is the working tree — cost: task ranges not separable in git.
- Task 1: *sql.DB field/vars inside db named `conn` (not `db`) — `db` would shadow the package name in db_test and read badly — cost: none.
- Task 1: store.go/store_test.go renamed db.go/db_test.go — file named after package — cost: none.
- Task 1: comments saying "the store" left for Task 15 (comments pass); CLAUDE.md layout line updated now — cost: none.
- Task 2: features keep their own narrow Model interfaces (chat.Model, memory.Model, search.Model) until their own task — swapping them now would touch every fake early; Tasks 9–13 switch to llmconnector.Model — cost: none.
- Task 3: seriesJSON test helper copied into garminconnector tests — the two test packages can't share a _test.go helper — cost: two copies of a test fixture.
- Task 3: no nil guard on worker.garmin for the count — a sync never runs without a client (Run returns early) — cost: a panic if that changes.
- Task 4: cmd/hash-password coverage 66.7% (main() untested) — the coverage gate only covers internal/; main is a 4-line wrapper, checked by hand (printf secret | go run → $2a$ hash; empty → exit 1) — cost: none.
- Task 6: route groups stay in internal/server as Feature values for now (DataRoutes, ChatRoutes, MemoryRoutes, SearchRoutes) — plan says "inside server for now"; Tasks 9–12 move them into features — cost: none.
- Task 6: ChatService gains EndStreams() so ChatRoutes takes the interface (tests pass fakes) instead of *LiveChats — cost: one more fake method.
- Task 6: TestCrossOriginPostRejected moved to server tests — cross-origin protection is the server's, not auth's — cost: none.
- Task 6: added TestDuplicateRoutePanics — plan says keep ServeMux's panic; pin it — cost: none.
- Task 7: chat's builder makes its own search.Embedder (not started) as the search_past searcher — the running embedder isn't reachable from a builder until Task 12/13 split history and search — cost: a second, idle Embedder value until then.
- Task 7: main passes garmin=nil to llmtools.Build — the Garmin client is still built inside newWorker until Task 9 — cost: none (no tool uses it yet).
- Task 7: type-count assertions moved from TestDefinitions to TestTypeListCountsStoredTypes (export_test TypeList) — the counts now live only in the system prompt — cost: none.
- Task 7: added TestInitRegistersChatTools — Review Focus "tools missing if a feature isn't imported" — cost: none.
- Task 8: errorlog keeps its own copy of db's time layout (not importing db, per plan, to avoid the cycle) — pinned by TestAddStoresTimeLikeDB — cost: two copies of one constant.
- Task 8: added coverage tests (zero time, bad stored time, bad link, closed db) — coverage gate 95% failed at 85.7% — cost: none.
- Task 9: garminsync has a temporary copy of writeJSON/writeError/internalError (httphelpers.go) — garminsync -> server -> chat -> garminsync is an import cycle until Task 11 — user approved doing 9-11 together; Task 11 removes the copy.
- Task 9: DecodeArguments, CheckRange/DayRange, DateRule, MaxRangeDays and List moved to llmtools — chat and garminsync tools both need them; chat keeps the cut — cost: llmtools grows.
- Task 9: garminsync tool tests use a small local runner (no size cut); cut, read_failed and unknown-tool tests stay in chat, which builds every registered tool — feature tests don't import chat.
- Task 9: Feature.Start uses slog.Default() as the worker's logger; main sets nothing else — keeps the Start(env, model, garmin) shape.
- Task 9: route test for status splits into StatusBody (pure JSON shape) plus a real-database test; the fake DataSource is gone.
- Task 10: chat/message queries moved from db to chat/data.go in Task 10, not 11 — memories tests and chat's AddMessageWithMemory needed them out of db first — cost: part of Task 11's data.go move done early.
- Task 10: memories has a temporary copy of the JSON helpers and readBody (httphelpers.go) — same cycle as Task 9 — removed in Task 11.
- Task 10: db exports InsertPiece, InsertArchivePieces and PieceDateLayout for chat and memories — the document writes stay in db until history.Add (Task 12) — cost: temporary exported names.
- Task 10: memory route tests rewritten on a real database (fake service gone); pure tool tests moved to memories with a local runner; cut, offered-order and full-turn tests stay in chat.
- Task 10: Start drops the nil-location fallback — config.Load always sets Location.
- Task 10: local variables named memories renamed entries; local chat variables renamed conversation — they shadowed the packages.
- Task 11: routes keep an unexported chatService seam (turns + chat reads) that *Service implements; route tests use the scripted fake — preserves the stream/error tests without a model; cost: one test-driven interface, as ChatService was before.
- Task 11: TestRememberSavesRowAndChangeTogether uses a failing SQL trigger, not a test hook — passed at once (behavior already held); verified by mutation (ignoring the memory error makes it fail).
- Task 11: the chat login test is dropped — server's TestFeatureRouteNeedsLogin covers every feature route.
- Task 11: server helpers got direct tests (ReadBody, InternalError) — coverage fell to 82% when their callers moved out.
- Task 11: smoke-ran the binary on a scratch database without keys: all feature routes answer, shutdown clean.
- Task 12: SearchCandidates (joins messages) moved to chats/data_search.go, not history — it reads chat's table and Task 13 moves it to search; history keeps only documents-table code.
- Task 12: vector Encode/Decode moved to history (the embedder writes vectors); Cosine stays in search.
- Task 12: Embedder.Start takes the *Waker; Embedder.Wake removed — one wake path; history.Start wakes once at start via Embedder.Start.
- Task 12: main's llmModel keeps a history.Model line (was search.Model) as compile-time check.
- Task 12: db fell to 90.6% coverage after the move; added tests for FormatTime zero, ScanAll query error, Open on a non-database file and the activity-types migration's read/write failures.
- Task 12: README and docs/architecture-map.md path updated to /api/history/status now (route changed this task); the rest of the map waits for Task 15.
- Task 13: `search` builds `search_past` as a plain `llmtools.Tool` (spec plus `Run`), not through chat's `toolSpec` list; chat's `toolSpec` and `handler` types are removed since `get_chat` is its only tool — one tool each needs no list — cost: none.
- Task 13: `chats.NewTools` drops its `now`, `searcher` and `cutoff` parameters; `search.NewTools(database, searcher, cutoff)` takes the last two — each feature takes only what its own tools use — cost: none.
- Task 13: the `get_chat` tests that sat in the search test file move to `chats/tools_chat_test.go`; the search_past tests that run a whole chat turn stay in chats — they need chat's turn runner — cost: none.
- Task 13: `chats.TestDefinitions` now expects `get_chat` before `search_past` — the registry follows Go's package start order and chats starts before search; the owner said tool order does not matter (plan question P1) — cost: none.
- Task 13: chat's tests import `search` and build `search_past` with `search.NewTools` and a fake searcher, so chat turns that call it still run end to end — cost: chat's tests depend on the search package.
- Task 13: search's tests get their own small runner and helpers (like memories) instead of chat's `Toolbox` — feature tests don't import chat's runner; `addChatEntry`, `openStore` and `userMessage` are copied, not shared — cost: a few duplicated test helpers. Owner, 2026-12-16: "having some duplicate test helpers is ok now."
- Task 13: `main.go` imports `search` with a blank import so its `init` registers `search_past` — search has no routes and no Start (not in the server list, D4), so nothing else links it; without the import the app silently lost the tool. Pinned by `TestMainBuildsEveryTool` (RED without the import) — cost: a blank import to keep in mind for any future tool-only feature.
- Task 13 follow-up: in `TestTool<Name>Definition` the tool name is written in CamelCase (`search_past` → `TestToolSearchPastDefinition`) — Go test names can't hold the snake_case name readably — cost: none.
- Task 13 follow-up: each new definition test first kept what was checked before, so the tests differed in strictness. Owner, 2026-12-16: "all the same way".
- Task 13 follow-up: the `get_activity` and `get_sleep` checks moved out of chat's `TestDefinitions` into garminsync, which owns those tools; `TestDefinitions` still checks every tool's name, order and that its parameters are an object schema — cost: none.
- Task 13 follow-up: only the 6 tools whose text was already checked got a definition test at first. Owner, 2026-12-16: "each tools should get a test".
- Task 13 follow-up: "the same way" means every `TestTool<Name>Definition` compares the whole description and the whole parameter schema (as JSON, so spacing does not count) through a `wantDefinition` helper in each package — checking both drops nothing the old tests checked — cost: any wording change in a tool fails its test, which is the point.
- Task 13 follow-up: ranged tools' tests build the description with `llmtools.DateRule`; the sentence itself is checked once, in `TestDateRule` in llmtools, which owns it — keeps "each text in one place" — cost: none.
- Future issue "Chat routes use a test-only service interface": the "Look again when" trigger (interface or fake grows, or route tests move to a real Service) is Claude's wording; the owner said only to record it as a future issue — cost: none.
- Task 14: the plan's `TestShutdownOrder` expected a "canceled reply row" after shutdown, but a stopped turn saves nothing (N6, `TestShutdownStopsTurn`); the test checks instead that only the user's row is kept and nothing logs "database is closed" — cost: none, it follows the agreed behavior.
- Task 14: the test's fake model reads the request body before waiting, because Go's test server only notices a client hanging up once the body is read; without it the test hung in cleanup — cost: none.
- Task 14: `Config.GarminBaseURL` is always set by `Load` to the library's `garminconnect.DefaultBaseURL`; no `GARMIN_BASE_URL` environment variable, so owners can't point the app elsewhere by mistake and the README doesn't change. `TestLoadGarminBaseURLIsGarmins` pins it — cost: a later wish to point at another host needs the env var added.
- Task 14: `garminconnector.NewGarmin(apiKey, baseURL)` now takes the address; the test-only `newGarmin`/`NewGarminAt` pair is gone — one constructor, the address comes from config — cost: none.
- Task 14: `TestShutdownOrder` runs the app with a fake Garmin whose data calls wait until the app hangs up, so a sync is running at shutdown; it checks the sync is closed as failed with its error row. Closing the database before the features makes it fail ("database is closed", sync left open) — cost: none.
- Task 14: `startFeatures` and `main.go` were already lean after Tasks 11–13, so Task 14's Step 3 changed nothing more there — cost: none.
- Task 15: the plan's Step 2 wants no `time.Now()` in `internal/` outside tests, but the stream's write deadline (`writeFrame` in `chats/stream.go`, already there on `main`) keeps it — the network compares a deadline with real time, so the app's clock (fixed in tests) would end every frame at once; a comment now says so — cost: one `time.Now()` the grep check reports.
- Task 15: each "(decision N)" / "(N4)" / "(plan P2)" comment was replaced with the rule it named, taken from the stage plans (3b, 3c, 3d) and the refactor questions; where the comment's own sentence already said it, the reference was just dropped — cost: none.
- Task 15: the architecture map's `GET /api/chats/status` row said "is a turn running"; the route answers `{"llm_connected": bool}`, so the row now says that — cost: none.
- Task 15: added a "Packages" section to `docs/architecture-map.md` (owner of each table, routes, tools, background work) and "Adding a feature" to `docs/guidelines/go.md`; the wording is Claude's — cost: the owner may want them written differently.
- Test helpers merged (owner: "merge all test helpers in one file"): per package, every external helper file goes into `helpers_test.go` and every internal one into `helpers_internal_test.go`, because Go's two test packages can't share a file — cost: garminsync's `helpers_test.go` is 1,465 lines, 453 of them Garmin JSON fixtures that were `tools_fixtures_test.go`.
- `db/helpers_exported_test.go` and `server/helpers_body_test.go` were left alone: they hold tests, not helpers, and are on the test-file-name list still waiting for the owner — cost: none.
- Utils/helpers rule (owner, 2026-12-16): only one code file broke it, `server/helpers.go` → `utils.go`, its tests `helpers_body_test.go` → `utils_test.go`. `db/helpers_exported_test.go` held tests of `db.go`'s helpers, so its tests moved into `db_test.go`. Old plans and designs that name `helpers.go` were left as written, since they record what was decided then — cost: none.
- "Every query returns the database error" tests (owner asked to stop tying them to close): renamed `TestQueriesReturnDatabaseErrors` in garminsync and memories; the database is broken by dropping every table (`breakDatabase` in each package's helpers), and each call must return an error containing SQLite's "no such table", so a query that hides or replaces the database error fails — cost: the check reads SQLite's error text.
- The other close-based tests (chats, history, errorlog, db, memories' `TestToolsReportAClosedDatabase`, `TestMemoryReadsOnAClosedDatabaseAreReported`, `TestClosedStoreErrors`) were left as they are; the owner named only the every-query test — cost: open question whether the same applies to them.
- `queries_closed_test.go` and `memories/closed_test.go` keep their names for now; where these tests live is part of the queries clean-up — cost: the file names still say "closed".
- `garminsync/phases.go` renamed `sync.go` (and its test) on the owner's word; the example in go.md's test-file rule now names `sync.go`; old plans and designs keep `phases.go` — cost: none.
- `garminsync/activities.go` (from `convert.go`, on the owner's word) holds the `Activity` type, `IsRun`, `runningMarker`, `toActivity` and `localStart`; `activities_test.go` (from `convert_test.go`) also takes `TestIsRun`. Left out: the SQL pieces (`localLayout`, `runningFilter`) and the activity queries stay in `queries_activities.go` until the queries clean-up; the activity tools stay in `tools_activities.go`; the sync's `activityChunk` stays in `sync.go` — cost: if the owner meant those too, a second move.
- Subject-first file names (owner's rule) applied to every `queries_*`, `tools_*` and `data_*` file with a subject, tests included: e.g. `activities_queries.go`, `activities_tools.go`, `chats/memory_data.go`, `chats/chat_tools_test.go`, `garminsync/closed_queries_test.go`. `queries_activityquery.go` became `activityquery_queries.go` by the same mechanical rule though "activityquery" is not a real subject — cost: a name the queries clean-up still has to fix. Old plans, designs and dated reviews keep the old names, except the open test-file-names review, which now names the current files.
- `garminsync/refused.go` renamed `retry_refused.go` (and its test) on the owner's word — cost: none.
- `activityquery_queries.go` (ActivityTypes, ActivitiesBetween, ActivityByID) merged into `activities_queries.go` on the owner's word; also fixed the `ActivityByID` comment that named `Activity` — cost: none.
- Fixed stale parameter names in comments: `UpsertActivity` ("a" → activity) and garminsync `New` ("db" → database); no full sweep for other such comments was done — cost: more stale names may remain.
- Owner decision (2026-12-17): `UpsertActivity` keeps dropping splits when distance, duration or type change, because Garmin lets you trim an activity, which changes its splits. Nothing was changed.
- Owner rule (2026-12-17): a function with no SQL in it is not a query. Moved `UpsertActivity`, `LatestActivities`, `scanActivity` and `readActivity` from `activities_queries.go` to `activities.go`, and their tests to `activities_test.go` / `activities_internal_test.go` (the write-fault table split: upsert cases → `TestUpsertActivityFailuresAreReported`, delete cases → `TestDeleteActivitiesNotInFailuresAreReported`). My calls: `scanActivity`/`readActivity` moved under the literal rule though they decode rows in `activityColumns` order, which stays in the queries file; the every-query test in `closed_queries_test.go` still lists `UpsertActivity` and `LatestActivities`; the rule is applied to activities only, not yet to the other `*_queries.go` files — cost: a second move if the owner wants these otherwise.
- No-SQL rule applied to splits: `SplitsItem`, `MarkNoSplits`, `Splits`, `RunsNeedingSplits` moved to `splits.go`; their tests to `splits_test.go` / new `splits_internal_test.go` (write-fault table split per function); `TestChangedRunGetsSplitsRetried` went to `activities_test.go` because it tests `UpsertActivity`; the test helpers `threeRunsAndStrength`, `runsNeedingSplits`, `testSplits` went to `helpers_test.go` — cost: a move back if the owner places them otherwise.
