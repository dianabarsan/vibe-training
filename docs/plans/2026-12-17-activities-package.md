# Activities Package Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans (the owner chose native execution) to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Move every piece of activity code (activities, splits, their Garmin fetches, tools and routes) out of `internal/garminsync` into a new `internal/activities` package that `garminsync` imports, so `garminsync` only syncs.

**Architecture:** The behaviour change comes first, inside `garminsync`: activity code stops touching `sync_failures`, and the sync clears and filters split failures itself. Then Garmin fetches are split from database writes so the sync can keep deciding what a failed request means. Then the code moves, in three steps: data layer, tools, routes.

**Tech Stack:** Go, SQLite (`internal/db`), `garmin-connect` library, `llmtools` registry.

**Spec:** `docs/designs/2026-12-17-activities-package-questions.md` (decisions 0–18).

## Global Constraints

- Each package does one thing. `garminsync` only syncs between Garmin and the app; anything that reads or serves activities goes through `activities` (decision 0).
- `activities` never imports `garminsync` (import cycle).
- The sync owns `sync_failures`, the `"splits:<id>"` key (`SplitsItem`) and `MaxAttempts` (decisions 3, 17). `activities` SQL never reads or writes `sync_failures` (decision 10).
- Clearing a changed or deleted run's split failures is a second write, after the activity write (decision 10).
- The sync adds given-up `"splits:"` runs to `run.tried` at the start of the splits phase (decision 11).
- `activities` registers its own tools; `garminsync` registers only the health tools until `health` exists (decisions 5, 18). Each package keeps its own small tools struct (decision 8).
- Routes: `activities` serves `GET /api/data/activities`, `GET /api/data/activities/{id}/splits`, `GET /api/data/activity-count` → `{counts, splits: {done, total}}`. `garminsync` serves `GET /api/data/sync-status` → `{state, lastSyncAt, retryAt, skippedItems, unavailable, historyFrom}`. `GET /api/data/status` is removed (decisions 12, 13).
- The web app is not changed; the Data page and the chat sync line stay broken until it is (decision 14).
- Test helpers needed by `activities` tests are copied from `garminsync` for now (decision 16).
- Health code does not move in this plan (decision 18).
- Project rules: subject-first file names (`activities_queries.go`); functions without SQL are not in `*_queries.go`; test files match the file they test; one `helpers_test.go` (and `helpers_internal_test.go`) per package, no tests in them; `TestTool<Name>Definition` per tool in the owning package; no one- or two-letter codes as names; 95% coverage per package; `make lint` 0 issues; one commit per task; log every own call in `docs/decision-log.md`.

## Calls made in this plan (not owner decisions; logged when executed)

- Garmin calls and database writes are separate functions (`Fetch…` vs `Replace…`/`MarkNoSplits`), so the sync can still send each failed Garmin request through `syncRun.failed`.
- Exported names drop the package name (go.md "no stutter"): `activities.Upsert`, `activities.Latest`, `activities.Counts`, `activities.Types`, `activities.Between`, `activities.ByID`. `Activity`, `Split`, `TypeCount`, `IsRun` keep their names.
- `activities.Start` follows the feature signature but has no `Shutdown` (no background work).

## Open (owner to answer before Task 5)

- **`GET /api/data/health-count`:** decision 13 has each call served by its own package, but `health` is designed later (decision 18). Until then, does `garminsync` serve `health-count` → `{health}`, or is it left out?

## Review Focus

1. A run whose splits failed `MaxAttempts` times, newer than an untried run: the untried run still gets its splits in the same sync (the "tried + 1" limit must count given-up runs). Pinned in Task 1.
2. A run edited in Garmin (distance changed) after its splits failed `MaxAttempts` times: the next sync fetches its splits again. Pinned in Task 1.
3. An activity deleted in Garmin whose splits had failed: its `"splits:<id>"` row is gone after the sync. Pinned in Task 1.
4. A Garmin error while fetching splits or activities still goes through `syncRun.failed` (throttle, rejected key, retry later), not returned as a database error. Pinned in Task 2.
5. Every route that existed (except `/api/data/status`) still answers behind the login check after the move. Pinned in Task 5.

---

### Task 1: The sync clears and filters split failures itself

**Files:**
- Modify: `internal/garminsync/activities.go` (`UpsertActivity`), `internal/garminsync/activities_queries.go` (`DeleteActivitiesNotIn`, drop `clearSplitsFailure`), `internal/garminsync/splits_queries.go` (`runsNeedingSplits`), `internal/garminsync/synclog_queries.go` (new `GivenUpSplits`), `internal/garminsync/sync.go` (`activityChunk`), `internal/garminsync/splits.go` (`syncRun.splits`)
- Test: `internal/garminsync/sync_test.go`, `internal/garminsync/splits_test.go`, `internal/garminsync/synclog_queries_test.go`, `internal/garminsync/activities_test.go`, `internal/garminsync/activities_queries_test.go`, fault tests in `*_internal_test.go`

**Interfaces:**
- Produces: `DeleteActivitiesNotIn(ctx, database, fromDay, toDay string, keep []int64) (deleted []int64, err error)`; `GivenUpSplits(ctx context.Context, database *db.DB) ([]int64, error)`; `UpsertActivity` unchanged signature, no longer touches `sync_failures`.

- [ ] **Step 1: Write the failing sync-level tests** in `sync_test.go`:
  - `TestChangedRunGetsSplitsRetried` (moved from `activities_test.go`, now driven through a sync): a run whose `"splits:1"` failed `MaxAttempts` times; Garmin changes its distance; after one sync, splits for run 1 are stored.
  - `TestDeletedRunLosesSplitFailures`: run 1 with a `"splits:1"` failure; Garmin no longer lists it; after a sync, `RetryableItems` and `SkippedItems` contain no `"splits:1"`.
  - In `splits_test.go`, `TestGivenUpRunsDoNotHideUntriedRuns`: runs 1–3 on newer days have `"splits:<id>"` at `MaxAttempts`; run 4 on an older day needs splits; after one sync, run 4 has splits and Garmin's `Series` was called only for run 4.
  - In `synclog_queries_test.go`, `TestGivenUpSplits`: items `"splits:1"` at `MaxAttempts`, `"splits:2"` below it, `"activities:…"` at `MaxAttempts` → `[]int64{1}`.
- [ ] **Step 2: Run** `go test ./internal/garminsync/ -run 'ChangedRunGetsSplitsRetried|DeletedRunLosesSplitFailures|GivenUpRunsDoNotHideUntriedRuns|GivenUpSplits'`. Expected: build failure (`GivenUpSplits` undefined); after a stub, the first three tests may already pass because the old code clears in the transaction — remove the clearing from `UpsertActivity` / `DeleteActivitiesNotIn` and the `sync_failures` join from `runsNeedingSplits` first, then confirm all four FAIL.
- [ ] **Step 3: Implement.** `activityChunk` clears `SplitsItem(id)` for every id `UpsertActivity` reports changed and every id `DeleteActivitiesNotIn` returns. `syncRun.splits` adds `GivenUpSplits` ids to `run.tried` before its loop. `RunsNeedingSplits` loses its `sync_failures` condition and the `splitsItemPrefix`/`MaxAttempts` arguments. Update the old tests that asserted the in-transaction clearing (`TestUpsertActivityChangeResetsSplits`, `TestRunsNeedingSplitsSkipsFailedRuns`, the clear cases in the write-fault tables) to the new behaviour; `TestRunsNeedingSplitsSkipsFailedRuns` becomes a test that `RunsNeedingSplits` ignores `sync_failures`.
- [ ] **Step 4: Run** `make test-go` and `make lint`. Expected: all pass, 0 issues, garminsync coverage ≥ 95%.
- [ ] **Step 5: Commit** `refactor: the sync clears and skips split failures; activity code no longer touches sync_failures`.

### Task 2: Garmin fetches split from database writes

**Files:**
- Modify: `internal/garminsync/activities.go`, `internal/garminsync/splits.go`, `internal/garminsync/sync.go`
- Test: `internal/garminsync/activities_test.go`, `internal/garminsync/splits_test.go`

**Interfaces:**
- Produces (in `garminsync`, moved by Task 3):
  - `FetchActivities(ctx context.Context, garmin garminconnector.Garmin, location *time.Location, from, to time.Time) ([]Activity, error)` — Garmin's list, converted with `toActivity`; the error is Garmin's, unwrapped.
  - `ReplaceBetween(ctx context.Context, database *db.DB, fromDay, toDay string, list []Activity) (touched []int64, err error)` — upserts each, deletes the others in `[fromDay, toDay]`, returns changed and deleted ids.
  - `FetchSplits(ctx context.Context, garmin garminconnector.Garmin, id int64) ([]Split, error)` — `Series` plus `Splits(splitMeters)` plus `toSplits`; returns `garminconnect.ErrNoDistance` and Garmin errors unwrapped.

- [ ] **Step 1: Write failing tests:** `TestFetchActivitiesConverts` (fake Garmin with one activity → one `Activity` with `Day` from local start), `TestFetchActivitiesReturnsGarminError` (fake returns `garminconnect.ErrRateLimited` → `errors.Is` holds), `TestReplaceBetweenReportsTouched` (stored 1, 2 in range; list has 1 changed and 3 new → touched `[1, 2, 3]` in some order, 2 deleted), `TestFetchSplitsNoDistance` (fake series without distance → `garminconnect.ErrNoDistance`).
- [ ] **Step 2: Run** them. Expected: FAIL, undefined functions.
- [ ] **Step 3: Implement** the three functions; `activityChunk` becomes fetch → `failed` on error → `ReplaceBetween` → clear touched → `ClearFailure(item)`; `runSplits` becomes `FetchSplits` → `ErrNoDistance` → `MarkNoSplits`, other error → `failed`, else `ReplaceSplits`.
- [ ] **Step 4: Run** `make test-go`, `make lint`. Expected: pass, 0 issues; the existing throttle and rejected-key sync tests still pass (Review Focus 4).
- [ ] **Step 5: Commit** `refactor: activity Garmin fetches are separate from their writes`.

### Task 3: `internal/activities` holds the activity data layer

**Files:**
- Create: `internal/activities/activities.go`, `activities_queries.go`, `splits.go`, `splits_queries.go`, their `_test.go` / `_internal_test.go`, `helpers_test.go`, `helpers_internal_test.go`, `export_test.go` if needed
- Modify: `internal/garminsync/*` (import `activities`), `internal/chats/tools.go`, `internal/chats/helpers_test.go`, `internal/chats/tools_test.go`
- Delete from `garminsync`: everything moved

**Interfaces:**
- Produces: package `activities` with `Activity`, `Split`, `TypeCount`, `IsRun`, `Upsert`, `ReplaceBetween`, `Latest`, `Counts`, `Types`, `Between`, `ByID`, `ReplaceSplits`, `MarkNoSplits`, `Splits`, `RunsNeedingSplits`, `SplitCounts`, `FetchActivities`, `FetchSplits`. `DeleteActivitiesNotIn` becomes unexported if only `ReplaceBetween` uses it.

- [ ] **Step 1: Move** the code and its tests with `git mv`/the move scripts; rename per "Calls made"; copy the needed test helpers (open store, `mustUpsert`, `run`, `testRun`, fault and corrupt-row helpers, `breakDatabase`, the parts of the fake Garmin the fetch tests use). Sync-level tests (`TestSyncFills…`, `TestChangedRunGetsNewSplits`, `TestRunThatStopsBeingARunLosesSplits`, `TestSplitsComputedForRuns`, `TestTreadmillRunWithoutDistance`, Task 1's tests) stay in `garminsync` (`sync_test.go`, `splits_test.go`). Split `closed_queries_test.go`: the activity queries go to an `activities` test of the same kind.
- [ ] **Step 2: Run** `go vet ./... && make test-go && make lint`. Expected: pass, 0 issues; `activities` and `garminsync` coverage ≥ 95%; same test count as before the task (moved, not lost).
- [ ] **Step 3: Docs:** CLAUDE.md layout gets `internal/activities/`; `docs/guidelines/go.md` feature list; `docs/architecture-map.md` packages table and tables owned.
- [ ] **Step 4: Commit** `refactor: activities package holds activities and splits`.

### Task 4: Activity tools move to `activities`

**Files:**
- Create: `internal/activities/tools.go` (`init` → `llmtools.Register(buildTools)`, `activityTools{database, location}`), `internal/activities/tools_test.go`
- Move: `internal/garminsync/activities_tools.go` → `internal/activities/activities_tools.go` (and its test)
- Modify: `internal/garminsync/tools.go` (health tools only), `cmd/vibe-training/main_test.go`

- [ ] **Step 1: Write the failing test** `TestInitRegistersActivityTools` in `internal/activities/tools_test.go`: built tools are exactly `list_activities`, `get_activity`. Move `TestToolListActivitiesDefinition` and `TestToolGetActivityDefinition` here; `garminsync`'s `TestInitRegistersGarminTools` expects only the four health tools.
- [ ] **Step 2: Run** them. Expected: FAIL.
- [ ] **Step 3: Move** the tool code; the activity tools read through `activities` functions.
- [ ] **Step 4: Run** `make test-go`, `make lint`. Expected: pass; `TestMainBuildsEveryTool` still finds all 11 tools.
- [ ] **Step 5: Commit** `refactor: activities registers its own tools`.

### Task 5: Routes and status split

**Files:**
- Create: `internal/activities/feature.go` (`Start(env llmtools.Env, _ llmconnector.Model, _ garminconnector.Garmin) *Feature`), `internal/activities/routes.go`, `internal/activities/routes_test.go`
- Modify: `internal/garminsync/routes.go` (`sync-status` replaces `status`; activity routes leave), `internal/garminsync/routes_test.go`, `cmd/vibe-training/main.go` (`startFeatures`), `cmd/vibe-training/main_test.go`, `docs/architecture-map.md`

- [ ] **Step 1: Write failing tests:** `TestActivityCount` (`GET /api/data/activity-count` with runs and one split → `{"counts":{"running":2},"splits":{"done":1,"total":2}}`, empty store → `{"counts":{},"splits":{"done":0,"total":0}}`); `TestSyncStatus` (`GET /api/data/sync-status` → only the six sync fields, nulls for unset times); `TestDataStatusIsGone` (`GET /api/data/status` → 404 through `server.New`); `TestStartFeaturesServesEveryRoute` lists the new routes. Move the `TestDataActivities*` and `TestDataSplits*` tests to `activities`.
- [ ] **Step 2: Run** them. Expected: FAIL.
- [ ] **Step 3: Implement**; `health-count` per the owner's answer to the open question.
- [ ] **Step 4: Run** `make test`, `make lint`, and a smoke run on port 47813 with a scratch database: login, then each route answers 200 (Review Focus 5).
- [ ] **Step 5: Commit** `refactor: activity routes and the split status calls`.
