# Stored FIT Files Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans (the owner chose native execution) to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Every task also goes through the review loop in `docs/guidelines/review.md`.

**Goal:** New runs get their FIT file downloaded once, stored zipped in the database, and parsed into splits (the watch's laps); one run can be fully refreshed by hand.

**Architecture:** `internal/activities` owns the new `activity_files` table, the FIT parsing (with `github.com/muktihari/fit`) and the splits. `internal/syncer` calls it: the sync downloads files for new, changed or unfinished runs, and a new refresh request waits in the worker's in-memory queue. `garminconnector.Garmin` swaps `Series` for `DownloadActivity`. The old splits code and `internal/garminsync` go.

**Tech Stack:** Go 1.27, SQLite (modernc), goose, `github.com/muktihari/fit` v0.28.8, React + TypeScript + Vitest.

**Spec:** `docs/designs/2026-12-22-stored-fit-files-design.md` (approved 2026-12-22). Field comparison: `docs/designs/2026-12-22-raw-vs-get-activity.md`.

## Global Constraints

- Follow `docs/guidelines/go.md`, `docs/guidelines/react.md`, `docs/guidelines/review.md`; at least 95% coverage per `internal/` package; `make lint` and `make test` pass at the end of every task.
- Standard SQL only, except `BLOB` (Postgres needs `BYTEA`; already in `docs/future-issues.md`).
- Times are stored with `db.FormatTime`; days are `YYYY-MM-DD`.
- The stored `splits` format does not change (`idx`, `distance_m`, `duration_s`, `avg_hr`, `elev_gain_m`, `partial`).
- Runs are `activities.IsRun(typeKey)`. Only runs get files.
- No file is downloaded for runs already stored, except a changed run, a run with neither splits nor a file, and a refreshed run.
- The app runs on port 47813, Vite on 47814; never 8080.
- Every call Claude makes goes into `docs/decision-log.md` at once.

## Claude's calls in this plan (owner: check these)

1. **Delete `internal/garminsync` in Task 3.** Decision 8 deletes `Series` and `FetchSplits`, and garminsync calls them, so it no longer compiles. The comparison doc (`docs/designs/2026-12-18-garminsync-vs-syncer.md`) is written. Cost if wrong: restore it from git.
2. **Which runs the sync downloads for:** a run in the synced list that is new or changed (`Upsert` reports `changed`), or that has neither a stored file nor splits (a failed download is retried, answer 3). The 186 runs with old splits never match, so decision 8 holds. Cost if wrong: a change to `needsFile`.
3. **A parse failure doesn't fail the activities type** of the sync. It writes an `errors` row (`parse_failed`), stores the file and leaves the run with no splits. A failed type would stop fetch history from ever finishing, and there is nothing to retry. Cost if wrong: one line in `fetchFiles`.
4. **A refresh writes a `sync_log` row** with trigger `activity_refresh`, `catchup` false and no detail rows. Its errors link to it, and `lastSyncAt` changes, so the page's activity list reloads. Catch-up planning only reads detail rows, so it isn't affected. Cost if wrong: a new way to link refresh errors.
5. **A refresh ended by a throttle, a rejected key or a 403 empties the refresh queue.** The worker takes the same state a sync would, and the refresh isn't run again by itself, like fetch history. Cost if wrong: the waiting refreshes are asked for again by hand.
6. **`partial` for a lap** is true when the lap is shorter than 1000 m, as a shorter last kilometre was before. Cost if wrong: a label in the splits table.
7. **Unzip limit:** at most 32 MiB of FIT data is read from the ZIP (a real run is 351 KB), so a hostile ZIP can't fill memory. Cost if wrong: one constant.
8. **Test FIT files are built in the tests** by a small package, `internal/activities/fittest`, with the library's encoder. No real file (it holds GPS) goes in `testdata/`. Cost if wrong: test setup only.
9. **The refresh button shows nothing on failure** (answer 7: "the page shows nothing except a button now"); the error goes to the browser console. Cost if wrong: a later UI task.

## Review Focus

1. A ZIP with no `.fit` entry, two entries, or a huge entry: `ParseLaps` returns an error, never panics or reads past the limit (Task 2, `TestParseLapsRejects`).
2. Laps with invalid fields (FIT "invalid" values: distance `0xFFFFFFFF`, heart rate `0xFF`, ascent `0xFFFF`): stored as 0 or NULL, never NaN (Task 2, `TestParseLapsInvalidFields`).
3. A refresh for a run deleted from Garmin: the run and its splits go, the file stays (Task 4, `TestRefreshDeletesMissingRun`).
4. A refresh asked for twice before it runs: it runs once (Task 4, `TestRefreshQueuesOnce`).
5. A download failure on one run doesn't stop the other runs' downloads in the same sync; a throttle does (Task 3, `TestFetchFilesGoesOnAfterFailure`, `TestFetchFilesStopsOnThrottle`).

---

### Task 1: The `activity_files` table and its queries

**Files:**
- Create: `internal/db/migrations/00013_activity_files.sql`
- Create: `internal/activities/files_queries.go`, `internal/activities/files_queries_test.go`
- Modify: `internal/activities/activities_queries.go` (add `Delete`), `internal/activities/activities_queries_test.go`
- Modify: `internal/db/migration_internal_test.go`

**Interfaces:**
- Produces:
  ```go
  // StoreFile stores zipped as activityID's file, replacing any stored one.
  func StoreFile(ctx context.Context, database *db.DB, activityID int64, zipped []byte, at time.Time) error
  // HasFile reports whether activityID has a stored file.
  func HasFile(ctx context.Context, database *db.DB, activityID int64) (bool, error)
  // Delete deletes the activity and its splits; its stored file stays. ErrNotFound when no such activity.
  func Delete(ctx context.Context, database *db.DB, id int64) error
  ```

New table (migration 13, new):

```sql
-- +goose Up
CREATE TABLE activity_files (
    activity_id   BIGINT PRIMARY KEY, -- no REFERENCES: the file stays when the run is deleted
    file          BLOB NOT NULL,      -- the ZIP as Garmin sent it (Postgres: BYTEA)
    downloaded_at TEXT NOT NULL       -- db.FormatTime
);
```

- [ ] **Step 1: Write failing tests**
  - `TestMigrationActivityFiles` (migration test): insert a row, then delete its activity from `activities`; the `activity_files` row is still there.
  - `TestStoreFileReplaces`: `StoreFile(id 1, []byte("a"), t1)` then `StoreFile(id 1, []byte("b"), t2)` → one row, `file = "b"`, `downloaded_at = db.FormatTime(t2)`.
  - `TestHasFile`: false before `StoreFile`, true after.
  - `TestDeleteKeepsFile`: a stored run with 2 splits and a file; `Delete` → `GetByID` returns `ErrNotFound`, no `splits` rows for it, `HasFile` still true. `Delete(999)` → `ErrNotFound`.
- [ ] **Step 2: Run** `go test ./internal/db ./internal/activities` → FAIL (undefined `StoreFile`).
- [ ] **Step 3: Implement** the migration and the three functions. `StoreFile` uses `INSERT … ON CONFLICT (activity_id) DO UPDATE`.
- [ ] **Step 4: Run** `make lint && make test-go` → PASS.
- [ ] **Step 5: Commit** `feat(activities): activity_files table`

---

### Task 2: Parsing a FIT file into splits

**Files:**
- Modify: `go.mod`, `go.sum` (add `github.com/muktihari/fit v0.28.8`)
- Create: `internal/activities/fittest/fittest.go` (non-test package, used only by tests)
- Create: `internal/activities/fit.go`, `internal/activities/fit_test.go`

**Interfaces:**
- Produces:
  ```go
  // package fittest
  // Lap is one lap of a test FIT activity file.
  type Lap struct {
      DistanceM float64 // TotalDistance; NaN writes the FIT invalid value
      TimerS    float64 // TotalTimerTime
      AvgHR     uint8   // 0xFF is FIT's invalid value
      AscentM   uint16  // 0xFFFF is FIT's invalid value
  }
  // Zip returns a ZIP holding one "<1>_ACTIVITY.fit" activity file with laps, as Garmin sends it.
  func Zip(t testing.TB, laps ...Lap) []byte

  // package activities
  // ParseLaps reads the FIT activity file inside zipped and returns its laps as splits.
  func ParseLaps(zipped []byte) ([]Split, error)
  ```
- Lap to `Split` (the `Split` struct is unchanged):
  - `Index`: 1, 2, … in file order
  - `DistanceM`: `TotalDistanceScaled()`, 0 when invalid
  - `DurationS`: `TotalTimerTimeScaled()` (timer time, pauses left out, as before), 0 when invalid
  - `AvgHR`: `AvgHeartRate`, 0 when `0xFF`
  - `ElevGainM`: `TotalAscent`, NULL when `0xFFFF`
  - `Partial`: `DistanceM < 1000` (call 6)
- Constant `maxFITBytes = 32 << 20` (call 7).

- [ ] **Step 1: Write failing tests**
  - `TestParseLaps`: `fittest.Zip(t, {1000, 356, 161, 5}, {678.8, 244, 165, 2})` → 2 splits: `{1, 1000, 356, 161, {5, true}, false}`, `{2, 678.8, 244, 165, {2, true}, true}`.
  - `TestParseLapsInvalidFields`: one lap with `NaN` distance, `AvgHR 0xFF`, `AscentM 0xFFFF` → `DistanceM 0`, `AvgHR 0`, `ElevGainM` not valid; no NaN anywhere.
  - `TestParseLapsNoLaps`: an activity with no laps → empty slice, nil error.
  - `TestParseLapsRejects` (table): not a ZIP; a ZIP with no `.fit` entry; a ZIP with two `.fit` entries; a FIT entry of `maxFITBytes+1` zero bytes (written with `zip.Deflate`, so the test ZIP stays small); a truncated FIT; a FIT that isn't an activity file (`file_id.type` course). Each → non-nil error.
- [ ] **Step 2: Run** `go test ./internal/activities -run ParseLaps` → FAIL.
- [ ] **Step 3: Implement** `fittest.Zip` with `filedef.NewActivity`, `mesgdef.NewLap(nil).Set…`, `encoder.New(w).Encode`, `archive/zip`; implement `ParseLaps` with `archive/zip`, `io.LimitReader(maxFITBytes+1)`, `decoder.New(…, decoder.WithMesgListener(filedef.NewListener()), decoder.WithBroadcastOnly())`, and a type check for `*filedef.Activity`.
- [ ] **Step 4: Run** `make lint && make test-go` → PASS.
- [ ] **Step 5: Commit** `feat(activities): parse FIT laps into splits`

---

### Task 3: The sync downloads and parses files; old splits code goes

**Files:**
- Modify: `internal/garminconnector/garmin.go`, `garmin_test.go`
- Create: `internal/activities/files.go`, `internal/activities/files_test.go`
- Modify: `internal/activities/splits.go`, `splits_queries.go` and their tests (delete old code)
- Modify: `internal/syncer/activities.go`, `failures.go`, `fake_garmin_test.go`, `fetch_internal_test.go`
- Delete: `internal/garminsync/` (call 1); Modify: `Makefile` (drop the garminsync exclusion)

**Interfaces:**
- `garminconnector.Garmin` (changed: `Series` removed, `DownloadActivity` added):
  ```go
  // DownloadActivity writes the activity's original file (a ZIP) to w.
  DownloadActivity(ctx context.Context, id int64, w io.Writer) error
  ```
- Produces in `activities`:
  ```go
  // FetchFile downloads activity id's file, as Garmin sends it (zipped).
  func FetchFile(ctx context.Context, garmin garminconnector.Garmin, id int64) ([]byte, error)
  // NeedsFile reports whether activity id is a run with neither a stored file nor splits.
  func NeedsFile(ctx context.Context, database *db.DB, id int64) (bool, error)
  ```
- Deleted from `activities`: `FetchSplits`, `toSplits`, `splitMetres`, `NeedsSplits`, `needsSplits`, `MarkNoSplits`, `GetRunsNeedingSplits`, `getRunsNeedingSplits`, and their tests. `ReplaceSplits`, `GetSplits` and `GetSplitCounts` stay.
- `syncer`:
  - `storeActivities` returns the ids that changed: `(changed []int64, err error)` (changed: it returned only `err`). With `deleteMissing` it is `ReplaceBetween`'s `touched`; otherwise the ids for which `Upsert` returned `true`.
  - New `func (run *run) fetchFiles(ctx context.Context, list []activities.Activity, changed []int64) error`, called by `fetchActivities` after `storeActivities`. For each run in `list`: if its id is in `changed` or `NeedsFile` → `FetchFile`, `StoreFile`, `ParseLaps`, `ReplaceSplits` (a parse error → `ReplaceSplits(nil)` and `failed(…, errParse{err})`, which doesn't count as the type failing; call 3). A failed download doesn't stop the others; errors are joined at the end; `endsRun` errors return at once.
  - `failed` gets back its `activityID int64` parameter, and `syncErrorDetail` its `ActivityID int64 \`json:"activity_id,omitempty"\`` (restored, as before fbc5d5f).
  - New code `codeParseFailed = "parse_failed"` and wrapper `errParse` (like `errStore`).

- [ ] **Step 1: Write failing tests**
  - `garminconnector`: `TestDownloadActivity`: an `httptest` server answers `GET /download-service/files/activity/42` with bytes `"zip"` → `DownloadActivity` writes `"zip"`.
  - `activities`: `TestFetchFile` (fake Garmin writes `fittest.Zip(...)` → same bytes back); `TestNeedsFile` (run without file or splits → true; with a file → false; with splits → false; a non-run → false).
  - `syncer` (`fetch_internal_test.go`; the fake's `DownloadActivity` records `call{Method: "Download", ID: id}` and writes `fittest.Zip` laps set per id):
    - `TestFetchActivitiesStoresFileAndSplits`: a new run → one Download call, `activity_files` row, splits = the laps.
    - `TestFetchActivitiesSkipsStoredRun`: the same run synced again unchanged → no second Download.
    - `TestFetchActivitiesRedownloadsChangedRun`: the run's distance changes → a second Download, the file replaced.
    - `TestFetchActivitiesKeepsOldSplitRuns`: a stored run with splits and no file → no Download (decision 8).
    - `TestFetchActivitiesRetriesMissingFile`: the first Download fails with a 500 → error row `failed` with `activity_id`; the next sync downloads it.
    - `TestFetchFilesGoesOnAfterFailure`: two runs, the first Download fails → the second is stored, the error comes back.
    - `TestFetchFilesStopsOnThrottle`: the first Download returns `ErrRateLimited` → `errThrottled`, no second Download.
    - `TestFetchActivitiesParseFailure`: the fake writes `"not a zip"` → file stored, no splits, one `errors` row code `parse_failed` with the activity id, and `fetchActivities` returns nil.
    - `TestFetchActivitiesNoFileForOtherTypes`: a strength activity → no Download.
- [ ] **Step 2: Run** `go test ./internal/garminconnector ./internal/activities ./internal/syncer` → FAIL.
- [ ] **Step 3: Implement**, delete the old code and `internal/garminsync`, drop `| grep -v /internal/garminsync` and its comment from the Makefile.
- [ ] **Step 4: Run** `make lint && make test-go` → PASS.
- [ ] **Step 5: Commit** `feat(syncer): download, store and parse run files`

---

### Task 4: Refresh requests in the worker

**Files:**
- Create: `internal/syncer/refresh.go`, `internal/syncer/refresh_internal_test.go`
- Modify: `internal/syncer/worker.go`

**Interfaces:**
- Consumes: Task 1 `Delete`, `StoreFile`; Task 2 `ParseLaps`; Task 3 `FetchFile`, `fetchFiles`'s per-run step.
- `Worker` (changed: two fields added):
  ```go
  refreshes []int64       // activity ids waiting for a refresh, oldest first; guarded by mutex
  wake      chan struct{} // capacity 1; a refresh was asked for
  ```
- `request` (changed: field added): `refresh int64 // activity id; 0 when not a refresh`
- Produces:
  ```go
  const triggerActivityRefresh = "activity_refresh"
  var errNotARun = errors.New("not a stored run")
  // RefreshActivity queues a full refresh of run id. It returns errNotARun when id isn't a stored run,
  // and errNotConnected, errHistoryKeyRejected, errHistoryForbidden or errHistoryThrottled when the
  // worker can't take it. An id already waiting is not queued twice.
  func (worker *Worker) RefreshActivity(id int64) error
  ```
- `run` loop (changed): before waiting on `requests`, it takes the oldest waiting refresh, if any; it also wakes on `wake`.
- A refresh run (`executeRefresh(ctx, id)`): `begin`; `startSync(…, triggerActivityRefresh, false, now, nil)` (call 4); `GetByID` for the day; `FetchActivities(day, day)`; not in the list → `Delete`; else `Upsert`, then the per-run file step of Task 3 (download, store, parse, replace splits); `finishRun`. A run-ending error empties `refreshes` (call 5).

- [ ] **Step 1: Write failing tests** (`synctest`, the Task 3 fake)
  - `TestRefreshActivity`: a stored run with old splits and no file → `RefreshActivity` → one Activities call for its day, one Download, the file stored, the splits replaced by the laps, a `sync_log` row with trigger `activity_refresh`.
  - `TestRefreshOverwritesFile`: a run with a stored file → the refresh downloads again and replaces it.
  - `TestRefreshDeletesMissingRun`: Garmin's list for the day lacks the run → the run and its splits are gone, its file stays, no Download.
  - `TestRefreshQueuesOnce`: during a running sync, `RefreshActivity(1)` twice and `RefreshActivity(2)` → after the sync, exactly one refresh of 1, then one of 2.
  - `TestRefreshRefusals` (table): not a stored run → `errNotARun`; a stored strength activity → `errNotARun`; no Garmin → `errNotConnected`; state key rejected / permissions error / throttled before `RetryAt` → the matching error; throttled after `RetryAt` → nil.
  - `TestRefreshThrottleEmptiesQueue`: refreshes 1 and 2 wait; 1's Download returns `ErrRateLimited` → state throttled, 2 never runs.
- [ ] **Step 2: Run** `go test ./internal/syncer -run Refresh` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make lint && make test-go` → PASS.
- [ ] **Step 5: Commit** `feat(syncer): refresh one run`

---

### Task 5: The refresh route and the button

**Files:**
- Modify: `internal/syncer/routes.go`, `internal/syncer/routes_internal_test.go`, `cmd/vibe-training/main_test.go` (`TestStartFeaturesServesEveryRoute`)
- Modify: `web/src/api/data.ts`, `web/src/api/data.test.ts`, `web/src/features/data/ActivityRow.tsx`, `web/src/features/data/DataPage.test.tsx`

**Interfaces:**
- Route: `POST /api/data/activities/{id}/refresh` → 202 with no body. Refusals as `{"error", "code"}` (`server.WriteErrorCode`):

  | Error | Status | Code |
  |---|---|---|
  | id not a number, or `errNotARun` | 400 | `bad_activity_id`, message `bad activity id` |
  | `errHistoryThrottled` | 409 | `throttled` |
  | `errHistoryKeyRejected` | 401 | `key_rejected` |
  | `errHistoryForbidden` | 403 | `permissions_error` |
  | `errNotConnected` | 401 | `not_connected` |
- Web:
  ```ts
  /** Asks the server to fully refresh run id (202). Throws on any other status. */
  export async function refreshActivity(id: number): Promise<void>
  ```
  `ActivityRow` shows a `Refresh` button next to a run's summary button. A click calls `refreshActivity`; success invalidates `statusKey`; failure goes to `console.error` (call 9).

- [ ] **Step 1: Write failing tests**
  - `TestRefreshRoute` (table): `POST …/42/refresh` for a stored run → 202 and a waiting refresh; `…/abc/refresh` → 400 `bad_activity_id`; each refusal → its status and code.
  - `data.test.ts`: `refreshActivity(42)` posts to `/api/data/activities/42/refresh`; a 409 rejects.
  - `DataPage.test.tsx`: a run row has a `Refresh` button and a strength row has none; clicking it calls `refreshActivity(id)`.
- [ ] **Step 2: Run** `go test ./internal/syncer ./cmd/vibe-training && make test-web` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make lint && make test` → PASS.
- [ ] **Step 5: Commit** `feat: refresh button for a run`

---

### Task 6: Docs

**Files:**
- Modify: `README.md` (splits come from the run's FIT file, the watch's laps; files are stored in the database; the Refresh button; runs stored before this stage keep their old splits and get no file unless refreshed)
- Modify: `CLAUDE.md` (layout: `internal/garminsync` gone; `internal/activities` holds the FIT files)
- Modify: `docs/architecture-map.md` (`activity_files` table, the refresh route, the `activity_refresh` trigger)
- Modify: `docs/designs/2026-12-18-syncer-package-design.md` (the "Splits are not fetched for now" note points to the stored FIT files design)

- [ ] **Step 1: Write the docs.**
- [ ] **Step 2: Run** `make lint` → PASS.
- [ ] **Step 3: Commit** `docs: stored FIT files`

---

Then `/code-review high` on the whole branch, per `docs/guidelines/review.md`.
