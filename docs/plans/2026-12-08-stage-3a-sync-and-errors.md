# Stage 3a: Sync and errors — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

Status: draft, for Diana's review.

**Goal:** Every sync and every error is recorded (`syncs`, `errors`), syncs start from explicit triggers (server start, app open, a 15-minute timer, Refresh), and a running sync can be stopped through the API.

**Architecture:** One goose migration adds `errors` and `syncs`, copies stage 2's `sync_log` into `errors` and drops it. `internal/store` gets the queries; `internal/garminsync` opens a `syncs` row per run, writes its errors and closes it with an outcome; `internal/server` replaces `POST /api/data/refresh` with `POST /api/data/sync` and adds `POST /api/data/sync/stop`; the web app sends the triggers.

**Tech Stack:** Go 1.27, `modernc.org/sqlite`, `pressly/goose/v3`, `testing/synctest`; React 19, TanStack Query, Vitest. No new dependencies.

**Spec:** `docs/designs/2026-12-08-stage-3-chat-context-design.md`. Stage 3 is built as three plans in order: 3a sync and errors, 3b chat with data, 3c memory and past search (decided).

## Decisions for this plan (with Diana)

1. **Explicit sync triggers.** The page calls `POST /api/data/sync {"trigger": "app_open"}` when the app opens and `{"trigger": "timer"}` every 15 minutes. `GET /api/data/status` no longer starts syncs (stage 2's `TriggerIfStale` call is removed) and becomes read-only.
2. **All syncs are the same, whatever triggers them.** The trigger is only recorded in `syncs.trigger`. Every sync retries every failed item; each item gets at most 3 attempts (`store.MaxAttempts`), after which it is dumped: skipped for good, never retried again. The Refresh button is a plain sync: stage 2's `ResetSkipped` (one more attempt per Refresh) is removed.
3. **Health kinds Garmin refuses: ignored in this plan** ("assume Garmin will send something"). Stage 2's refused-kind code is left as it is and not extended.
4. **Stop: route only in 3a.** `POST /api/data/sync/stop` and the `stopped_by_user` outcome are built and tested in code; the button comes with chat in plan 3b.
5. **No new UI in 3a.** The header sync status is left for a later design pass. 3a is the backend (tables, `sync_log` move, `POST /api/data/sync` with trigger, stop route, retry rule) plus two small page calls: sync on app open, and the 15-minute timer.
6. **A trigger during a running sync is skipped.** No queued follow-up sync (stage 2's queue of one is removed); the running sync covers "now". Data that lands meanwhile waits for the next trigger.
7. **The 15-minute timer restarts after every sync, whatever triggered it** ("reset trigger anyway every time sync runs for whatever reason"). The next timer sync is 15 minutes after the last sync ended. The page restarts its own timer whenever it starts a sync (app open, timer, Refresh; new chat in 3b). It doesn't check for syncs started elsewhere (another tab or device, a server restart); the occasional extra sync that causes is ignored.
8. **A sync cut off by the server stopping is `failed`.** A clean shutdown closes its `syncs` row as `failed`; after a crash, the next start marks any still-open rows `failed`. The next sync resumes from saved progress as in stage 2.
   - It gets an `errors` row (`type = sync`, code `interrupted`, message "server stopped during sync", or "server crashed during sync" when found at the next start), linked from `syncs.error_id`, so a redeploy is told apart from Garmin trouble.
9. **A sync that leaves anything undone is `failed`**, including one that stops at an item waiting for its next attempt. Its `error_id` points to the error it stopped on. A chat message waiting on it is then sent on with "data may be old" (`data_fresh = false`). `done` means everything in the window was saved, or dumped after 3 attempts.
10. **No "Fetch another year" button in 3a.** It is removed from the Data page. The route `POST /api/data/fetch-year` and the worker code stay: Diana calls the route by hand once to fetch one more year for her copy; its sync is recorded with trigger **`fetch_year`**.

## Global Constraints

- `docs/guidelines/go.md` and `docs/guidelines/react.md` apply to every task; each task goes through the review loop in `docs/guidelines/review.md`.
- Standard SQL only (works on SQLite and Postgres): `||` for string concatenation, `CAST(x AS TEXT)`, no JSON functions.
- Times are TEXT in fixed-width RFC 3339, days TEXT `YYYY-MM-DD`, as in stage 2's tables.
- `errors.type` values: `tool`, `model`, `sync`, `embedding`. This plan writes only `sync`.
- `syncs.trigger` values: `server_start`, `app_open`, `timer`, `refresh`, `fetch_year` (`new_chat` arrives in plan 3b). `syncs.outcome` values: `done`, `stopped_by_user`, `failed`.
- `errors.link_id` for `type = sync` is the `syncs.id`; no database foreign key (decided).
- Never run the app on port 8080; the app uses 47813, Vite 47814.

## Review Focus

1. **Server killed mid-sync (crash, `docker kill`)** → the next start marks the open `syncs` row `failed` with an `interrupted` error ("server crashed during sync"), then syncs normally. Test in Task 2.
2. **A trigger while throttled** (waiting 5 minutes) → skipped: no second sync, no queued one, no row. Test in Task 2.
3. **Stop while throttled** → the wait ends at once, the row is `stopped_by_user`, progress kept. Test in Task 2.
4. **`POST /api/data/sync` with no body, bad JSON, or `{"trigger": "server_start"}`** (a server-only trigger) → 400, no sync. Test in Task 3.
5. **Old `sync_log` rows with an empty reason or an item containing a quote** → copied into `errors` without breaking the migration. Test in Task 1.

---

### Task 1: `errors` and `syncs` tables, `sync_log` moved

**Files:**
- Create: `internal/store/migrations/00005_errors_and_syncs.sql`, `internal/store/errors.go`, `internal/store/syncs.go`, `internal/store/errors_test.go`, `internal/store/syncs_test.go`
- Modify: `internal/store/synclog.go` (remove `Event`, `LogEvent`, `Events`; keep the `sync_failures` functions except `ResetSkipped`, removed per decision 2), `internal/store/synclog_test.go`, `internal/store/synclog_internal_test.go`

**Interfaces:**
- Produces:
  - `type Error struct { ID int64; At time.Time; Type, Code, Message, Detail, ToolName string; LinkID int64 }` (`LinkID` 0 = none)
  - `func (store *Store) RecordError(ctx context.Context, e Error) (int64, error)`
  - `func (store *Store) Errors(ctx context.Context, errorType string, limit int) ([]Error, error)` (newest first; for tests and later debug tools)
  - `type Sync struct { ID int64; StartedAt, EndedAt time.Time; Trigger, FromDay, ToDay, Outcome string; Activities, HealthDays, Splits int; ErrorID int64 }`
  - `func (store *Store) StartSync(ctx context.Context, trigger string, at time.Time) (int64, error)`
  - `type SyncEnd struct { EndedAt time.Time; FromDay, ToDay, Outcome string; Activities, HealthDays, Splits int; ErrorID int64 }`
  - `func (store *Store) FinishSync(ctx context.Context, id int64, end SyncEnd) error` (sets `duration_ms` from `started_at`)
  - `func (store *Store) OpenSyncs(ctx context.Context) ([]int64, error)` (rows with no `ended_at`)
  - `func (store *Store) Syncs(ctx context.Context, limit int) ([]Sync, error)` (newest first)

- [ ] **Step 1: Write the failing tests**

```go
func TestRecordErrorRoundTrip(t *testing.T)        // all fields back from Errors("sync", 10); LinkID 0 stored as NULL
func TestErrorsFilteredByTypeNewestFirst(t *testing.T)
func TestStartAndFinishSync(t *testing.T)          // StartSync → OpenSyncs has it; FinishSync → closed, duration_ms = ended-started, counts and outcome kept
func TestSyncsNewestFirst(t *testing.T)
func TestMigrationMovesSyncLogIntoErrors(t *testing.T) // in synclog_internal_test.go: migrate to 00004, insert sync_log rows
    // (one "throttled", one "failed" with attempt 2, one with empty reason, one with item `sleep:"x"`), migrate up:
    // errors rows type "sync", code = old kind, message = reason, detail = {"phase":…,"item":…,"attempt":…,"requests_so_far":…},
    // link_id NULL; table sync_log gone
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/store/...`
Expected: FAIL (undefined `RecordError`, `StartSync`; no table `errors`).

- [ ] **Step 3: Write migration `00005_errors_and_syncs.sql`**

Columns as decided in the spec, item 9 (`errors`, `syncs`); index `errors (type, at)` and `syncs (started_at)`. `syncs.error_id` references `errors(id)`. Copy with `INSERT INTO errors (at, type, code, message, detail) SELECT at, 'sync', kind, reason, '{"phase":"' || phase || '","item":"' || REPLACE(item, '"', '\"') || '","attempt":' || CAST(attempt AS TEXT) || ',"requests_so_far":' || CAST(requests_so_far AS TEXT) || '}' FROM sync_log ORDER BY at, id`, then `DROP TABLE sync_log`. The Down migration recreates `sync_log` empty and drops the two tables.

- [ ] **Step 4: Implement the store functions in `errors.go` and `syncs.go`; remove `Event`, `LogEvent`, `Events`, `ResetSkipped` and their tests**

- [ ] **Step 5: Run `go test ./internal/store/...`** — expected PASS. (`go build ./...` fails in `garminsync` until Task 2; that's expected.)

- [ ] **Step 6: Commit** — `feat(store): errors and syncs tables; sync_log moved into errors`

### Task 2: The worker records syncs and errors, triggers and stop

**Files:**
- Modify: `internal/garminsync/worker.go`, `internal/garminsync/phases.go`, `internal/garminsync/worker_test.go`, `internal/garminsync/helpers_test.go`, `internal/garminsync/phases_test.go`, `cmd/vibe-training/main.go`

**Interfaces:**
- Consumes: Task 1's `RecordError`, `StartSync`, `FinishSync`, `OpenSyncs`.
- Produces:
  - Trigger constants: `TriggerServerStart = "server_start"`, `TriggerAppOpen = "app_open"`, `TriggerTimer = "timer"`, `TriggerRefresh = "refresh"`, `TriggerFetchYear = "fetch_year"`.
  - `func (worker *Worker) Sync(trigger string)` — replaces `Trigger`, `Refresh` and `TriggerIfStale`. Starts a sync unless one is running or throttled, or the worker is not connected or rejected (then it does nothing: decision 6).
  - `func (worker *Worker) Stop()` — ends a running sync (including a throttle wait) with outcome `stopped_by_user`; no-op otherwise.
  - `FetchAnotherYear()` keeps its rules and starts its sync with `TriggerFetchYear` (decision 10).
  - `Run` marks open rows from a crash `failed` (decision 8), then syncs with `TriggerServerStart`.

- [ ] **Step 1: Write the failing tests** (fake Garmin and `synctest`, as stage 2's tests)

```go
func TestSyncRecordsRow(t *testing.T)               // Sync(TriggerAppOpen) → one syncs row: trigger "app_open", outcome "done", window and counts filled
func TestServerStartSyncIsRecorded(t *testing.T)    // Run → first row trigger "server_start"
func TestTriggerDuringSyncIsSkipped(t *testing.T)   // Sync twice while the first runs → exactly one row (decision 6)
func TestTriggerWhileThrottledIsSkipped(t *testing.T) // Review Focus 2
func TestThrottleIsAnError(t *testing.T)            // errors row type "sync", code "throttled", link_id = sync id; sync then finishes "done"
func TestItemFailureFailsTheSync(t *testing.T)      // one item fails → outcome "failed", error_id → errors row code "failed" (decision 9)
func TestItemDumpedAfterThreeAttempts(t *testing.T) // three syncs, item fails each → third is "done", item never asked again (decision 2)
func TestEverySyncRetriesFailedItems(t *testing.T)  // Sync(TriggerTimer) retries an item that failed once; no Refresh needed
func TestStopEndsSync(t *testing.T)                 // Stop mid-sync → "stopped_by_user"; next Sync resumes from saved progress
func TestStopWhileThrottled(t *testing.T)           // Review Focus 3
func TestShutdownFailsSync(t *testing.T)            // cancel ctx mid-sync → row "failed", error code "interrupted", message "server stopped during sync"
func TestCrashedSyncFailedAtNextStart(t *testing.T) // open row left in store → Run marks it "failed", code "interrupted", "server crashed during sync" (Review Focus 1)
func TestFetchAnotherYearTrigger(t *testing.T)      // its sync row has trigger "fetch_year"
```

Remove the tests for the queued follow-up sync, `Refresh`'s reset and `TriggerIfStale`.

- [ ] **Step 2: Run `go test ./internal/garminsync/...`** — expected FAIL (undefined `Sync`, `Stop`).

- [ ] **Step 3: Implement**

`sync` takes the trigger: `StartSync` before the run, `FinishSync` after it, with the run's window and saved counts. `throttled` and `recordFailure` call `RecordError` (detail JSON as in the migration) instead of `LogEvent`. Outcome: `done` only when the run is complete; otherwise `failed` with `ErrorID` of the error it stopped on (key rejected and store errors write their own `errors` row). `Stop` cancels a per-sync context; `finish` tells a stop from a shutdown by which context ended. Remove the pending-trigger queue, `ResetSkipped`'s use and `TriggerIfStale`. In `main.go`, nothing changes except the worker calls the server uses (Task 3).

- [ ] **Step 4: Run `go test -race ./internal/garminsync/...`** — expected PASS.

- [ ] **Step 5: Commit** — `feat(garminsync): record syncs and errors; explicit triggers; stop`

### Task 3: `POST /api/data/sync`, stop, read-only status

**Files:**
- Modify: `internal/server/data.go`, `internal/server/server.go`, `internal/server/data_test.go`, `internal/server/helpers_test.go`

**Interfaces:**
- Consumes: Task 2's `Worker.Sync(trigger)`, `Worker.Stop()`.
- Produces: `DataSource` gains `Sync(trigger string)` and `Stop()`, loses `Refresh()` and `TriggerIfStale()`. Routes: `POST /api/data/sync` (body `{"trigger": "app_open" | "timer" | "refresh"}`, 204), `POST /api/data/sync/stop` (204), `POST /api/data/refresh` removed, `GET /api/data/status` read-only.

- [ ] **Step 1: Write the failing tests**

```go
func TestDataSyncPassesTrigger(t *testing.T)     // each of app_open, timer, refresh → 204, fake records Sync(that trigger)
func TestDataSyncRejectsBadTrigger(t *testing.T) // no body, "{", {"trigger":""}, {"trigger":"server_start"}, {"trigger":"fetch_year"} → 400, no Sync (Review Focus 4)
func TestDataSyncStop(t *testing.T)              // → 204, fake records Stop
func TestDataStatusStartsNoSync(t *testing.T)    // GET status → fake records no Sync
func TestDataRefreshRouteGone(t *testing.T)      // POST /api/data/refresh → 404 or 405
```

Extend `TestDataRoutesNeedLogin` with the two new routes.

- [ ] **Step 2: Run `go test ./internal/server/...`** — expected FAIL.

- [ ] **Step 3: Implement the handlers and routes.** Body read with `http.MaxBytesReader` (1 KB) and `json.Decoder`.

- [ ] **Step 4: Run `make test` and `make lint`** — expected PASS for Go (web still calls the old route until Task 4).

- [ ] **Step 5: Commit** — `feat(server): POST /api/data/sync with trigger, stop route, read-only status`

### Task 4: The web app sends triggers; no year button

**Files:**
- Create: `web/src/features/sync/useSyncTimer.ts`, `web/src/features/sync/useSyncTimer.test.ts`
- Modify: `web/src/api/data.ts`, `web/src/api/data.test.ts`, `web/src/features/data/DataPage.tsx`, `web/src/features/data/DataPage.test.tsx`, `web/src/Session.tsx`, `web/src/App.test.tsx`, `README.md`

**Interfaces:**
- Consumes: Task 3's routes.
- Produces: `export type SyncTrigger = "app_open" | "timer" | "refresh"`; `export function sync(trigger: SyncTrigger): Promise<void>` (replaces `refresh`); `export function useSyncTimer(): (trigger: SyncTrigger) => void` — starts a sync and restarts the 15-minute timer (decision 7); used by `Session` for `app_open` and passed to the Data page for Refresh.

- [ ] **Step 1: Write the failing tests**

```ts
test("sync posts the trigger")                       // data.test.ts: POST /api/data/sync, body {"trigger":"refresh"}
test("syncs once when the app opens logged in")       // App/Session: one sync("app_open") after login or a logged-in start
test("syncs every 15 minutes after the last page sync") // fake timers: 15 min after app_open → sync("timer"); again 15 min later
test("refresh restarts the timer")                   // Refresh at minute 10 → next timer sync at minute 25, none at 15
test("no fetch another year button")                 // DataPage: the button is gone
```

- [ ] **Step 2: Run `cd web && npm test`** — expected FAIL.

- [ ] **Step 3: Implement.** Remove the "Fetch another year" button and its mutation from `DataPage` (keep `fetchYear` out of the client too: the route is called by hand). The timer stops on logout.

- [ ] **Step 4: README.** Data section: syncs run at server start, when the app opens, every 15 minutes while it's open, and on Refresh; failed items get 3 attempts; one more year of history is fetched by calling `POST /api/data/fetch-year` once by hand (with the session cookie), with the exact `curl` line.

- [ ] **Step 5: Run `make test` and `make lint`** — expected PASS, coverage ≥ 95%.

- [ ] **Step 6: Commit** — `feat(web): sync triggers from the page, 15-minute timer; no year button`

### Task 5: Record the stage 3 decisions in the main design

**Files:**
- Modify: `docs/designs/2026-12-04-training-app-design.md`, `CLAUDE.md`

- [ ] **Step 1:** Apply the spec's "Changes to the main design" to the main design (stage list 1–10, non-goal and anti-goal changes, about-me, the budget item).
- [ ] **Step 2:** CLAUDE.md: `POST /api/data/sync` replaces refresh where commands or routes are mentioned (only if they are).
- [ ] **Step 3: Commit** — `docs: record stage 3 decisions in the main design`
