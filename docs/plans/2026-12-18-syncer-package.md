# `syncer` Package Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: the owner picks the execution method after reading this plan (see the end). Steps use checkbox (`- [ ]`) syntax for tracking.

**Status:** approved by the owner, 2026-12-18.

**Goal:** Replace the Garmin sync with a new package, `internal/syncer`, that syncs each data type on its own from the sync log, and fetches history month by month from a date the user picks. `internal/garminsync` stays in the repo, unwired, for comparison.

**Architecture:** One migration reshapes the sync tables. The package splits by job: log queries (`sync_log`, `sync_log_detail`), a pure planner that decides which types to fetch and over which days, one fetcher for activities and one for health types, the fetch history month walk with its own table, and a worker that runs one run at a time and owns the state. Routes and `main.go` wiring follow the feature layout in `docs/guidelines/go.md`.

**Tech Stack:** Go (standard library, `database/sql`, SQLite through `modernc.org/sqlite`, goose SQL migrations), React + TypeScript (Vite, Vitest, TanStack Query).

**Spec:** `docs/designs/2026-12-18-syncer-package-design.md` (approved 2026-12-18). Background: `docs/designs/2026-12-18-garminsync-simplify-findings.md`.

## Global Constraints

- Follow `docs/guidelines/go.md` and `docs/guidelines/react.md`. Read the time through `env.Now` / the worker's `now`, never `time.Now()`.
- "today" and every day boundary are in the configured location (`env.Config.Location`).
- Standard SQL only (SQLite and Postgres); a new migration file, old migrations not edited.
- Item types (`sync_log_detail.item_type`, `fetch_history.item_type`): `activities`, `sleep`, `daily`, `hrv`, `vo2max`. Order of work in a sync and in a fetch history: `sleep`, `daily`, `hrv`, `vo2max`, then `activities` (owner, 2026-12-18: health is faster).
- Worker states (`Status.State`, JSON `state`): `not_connected`, `idle`, `syncing`, `throttled`, `key_rejected`, `permissions_error`. There is no `up_to_date` state; whether the last sync succeeded is `Status.LastSyncDone` (owner, 2026-12-18).
- Throttle wait: 5 minutes. Skip rule: a type whose last 3 catch-up rows today are all `success = false, retry = false` gets no catch-up for the rest of the day.
- Every sync error goes to `errors` (definition in Task 4) with `type = "sync"` and `link_id` = the sync id.
- No per-item failure tracking, no refused types, no 403 workaround, no shared "data type" abstraction.
- Coverage: 95% per `internal/` package (the `GO_MIN_COVERAGE` check in `make test-go`). `make lint` and `make test` pass at the end of every task.
- Names in the package are unexported unless another package uses them (`Start`, `Feature`, `Status`, the `State*` constants).

## Shared definitions

These exist today; the plan uses them as they are unless a task says what changes.

**Stored time format** (`internal/db/db.go`): every instant column is TEXT, `db.FormatTime(t)` writes `t.UTC().Format("2006-01-02T15:04:05.000000000Z")` (fixed width, so instants sort as text); the zero time is stored as `""`. `db.ParseTime(s string) (time.Time, error)` reverses it. Days are TEXT `YYYY-MM-DD` (`time.DateOnly`).

**Database helpers** (`internal/db`):
```go
func Open(ctx context.Context, path string, location *time.Location) (*DB, error) // creates the folder, opens SQLite, runs every migration
func (database *DB) SQL() *sql.DB
func (database *DB) InTx(ctx context.Context, work func(*sql.Tx) error) error   // commits when work returns nil
func FormatTime(moment time.Time) string
func ParseTime(value string) (time.Time, error)
```

**Garmin client** (`internal/garminconnector/garmin.go`):
```go
type Garmin interface {
    Activities(ctx context.Context, from, to time.Time) ([]garminconnect.Activity, error) // walks pages of 99 until an empty page
    Series(ctx context.Context, id int64) (garminconnect.ActivitySeries, error)
    Dailies(ctx context.Context, from, to time.Time) ([]garminconnect.DailySummary, error)
    Sleep(ctx context.Context, from, to time.Time) ([]garminconnect.Sleep, error)
    HRV(ctx context.Context, from, to time.Time) ([]garminconnect.HRVSummary, error)
    VO2Max(ctx context.Context, from, to time.Time) ([]garminconnect.VO2MaxDay, error)
    RequestCount() int  // requests sent since the last ResetRequestCount
    ResetRequestCount() // at the start of each run
}
```
Garmin errors (compare with `errors.Is`): `garminconnect.ErrRateLimited` (`"garmin: rate limited"`, HTTP 429), `garminconnect.ErrForbidden` (`"garmin: forbidden"`, HTTP 403), `auth.ErrInvalidKey` (`"auth: API key rejected"`, HTTP 401), `garminconnect.ErrNoDistance` (`"garmin: activity series has no distance data"`). HTTP 204 is not an error: the library returns no entry for that day.

**Activities** (`internal/activities`):
```go
type Activity struct {
    ID            int64
    StartLocal    time.Time // local wall-clock start, offset kept
    Day           string    // local calendar day, YYYY-MM-DD
    TypeKey       string
    TypeID        int64
    ParentTypeID  int64
    ParentTypeKey string    // filled by the store
    Name          string
    DistanceM     float64
    DurationS     float64
    AvgHR         float64
    Raw           json.RawMessage
}
type Split struct {
    Index     int
    DistanceM float64
    DurationS float64
    AvgHR     float64
    ElevGainM sql.Null[float64]
    Partial   bool
}
func IsRun(typeKey string) bool // type key contains "running"
func FetchActivities(ctx context.Context, garmin garminconnector.Garmin, location *time.Location, from, to time.Time) ([]Activity, error) // Garmin's error unchanged
func Upsert(ctx context.Context, database *db.DB, activity Activity) (changed bool, err error) // changed: new, or distance, duration or type differ from the stored row; a changed activity loses its splits and its no-splits mark
func ReplaceBetween(ctx context.Context, database *db.DB, fromDay, toDay string, list []Activity) (touched []int64, err error) // upserts list, deletes the stored activities of [fromDay, toDay] not in list; touched = IDs changed or deleted
func FetchSplits(ctx context.Context, garmin garminconnector.Garmin, id int64) ([]Split, error) // garminconnect.ErrNoDistance for a run without distance
func ReplaceSplits(ctx context.Context, database *db.DB, activityID int64, splits []Split) error // no splits = marks "no splits"
func MarkNoSplits(ctx context.Context, database *db.DB, activityID int64) error
```

**Health** (`internal/health`):
```go
const (
    TypeDaily  = "daily"
    TypeSleep  = "sleep"
    TypeHRV    = "hrv"
    TypeVO2Max = "vo2max"
)
var Types = []string{TypeDaily, TypeSleep, TypeHRV, TypeVO2Max}
type Day struct {
    Day string          // YYYY-MM-DD
    Raw json.RawMessage // Garmin's JSON for that day
}
func FetchDays(ctx context.Context, garmin garminconnector.Garmin, healthType string, from, to time.Time) ([]Day, error) // Garmin's error unchanged
func UpsertDay(ctx context.Context, database *db.DB, healthType, day string, raw json.RawMessage) error
```
Table `health_days (type TEXT NOT NULL, day TEXT NOT NULL, raw TEXT NOT NULL, PRIMARY KEY (type, day))`.

**Feature environment** (`internal/llmtools`): `type Env struct { DB *db.DB; Config config.Config; Now func() time.Time }`; `env.Config.Location` is the `*time.Location` for days.

**Server helpers** (`internal/server/utils.go`):
```go
func WriteJSON(writer http.ResponseWriter, status int, value any)
func WriteError(writer http.ResponseWriter, status int, message string) // {"error": message}
func InternalError(writer http.ResponseWriter, what string, err error)  // logs, answers 500 {"error": "internal error"}
func ReadBody(writer http.ResponseWriter, request *http.Request, target any) bool // JSON, unknown fields refused; 413 / 400 on failure
```

## Review Focus

1. **Midnight during a sync:** a sync that starts at 23:59 and ends at 00:01 keeps "today" = its start day for every job and every query. Test `TestTodayFixedAtStart` in Task 5.
2. **Non-UTC zone:** "today", "catch-up today" and the 3-failures count use local days. Tests run in UTC+2 (`TestTypeHistoryLocalDay`, Task 2).
3. **Stop during fetch history:** checkpoints stay, unfinished rows become retry, nothing restarts it by itself, and `resume: true` goes on from the checkpoints. Tests in Task 6.
4. **Bad fetch history request:** a missing, malformed or future date with `resume: false` gets 400; a request while a run is going gets 409 `history_running`; `resume: true` with nothing to resume gets 409 `nothing_to_resume`. Test in Task 7.
5. **Sync asked while throttled:** refused until the wait ends; the worker then starts the next sync by itself (normal syncs only). Test in Task 5.

## File map

| File | Job |
|---|---|
| `internal/db/migrations/00012_sync_log.sql` | rename `syncs` → `sync_log`, add `catchup`; create `sync_log_detail`, `fetch_history`; drop `sync_progress`, `sync_failures`, `refused_health_types` |
| `internal/syncer/log_queries.go` | `sync_log` and `sync_log_detail` reads and writes |
| `internal/syncer/days.go` | day helpers |
| `internal/syncer/plan.go` | pure: which types this sync fetches, and their day ranges |
| `internal/syncer/activities.go` | fetch and store activities with their splits for a range |
| `internal/syncer/health.go` | fetch and store one health type for a range |
| `internal/syncer/failures.go` | classify Garmin errors, write `errors` rows |
| `internal/syncer/worker.go` | the worker: state, run loop, one run at a time, stop, throttle, restart |
| `internal/syncer/sync.go` | one sync: start rows, run each job, set results, finish |
| `internal/syncer/history.go`, `history_queries.go` | fetch history: month walk and the `fetch_history` table |
| `internal/syncer/feature.go`, `routes.go` | `Start`, `Shutdown`, `Status`, HTTP routes |
| `internal/health/health_queries.go` | new read `HasDay` |
| `internal/server/utils.go` | new helper `WriteErrorCode` |
| `cmd/vibe-training/main.go` (+ test) | wire `syncer` in place of `garminsync` |
| `internal/chats/service.go`, `turn.go` (+ tests) | read `syncer.Status` |
| `web/src/api/data.ts`, `web/src/features/data/*` | drop the status panel and fetch year; add the fetch history controls |
| `Makefile` | leave `internal/garminsync` out of `test-go` |

---

### Task 1: Migration and test list

**Files:**
- Create: `internal/db/migrations/00012_sync_log.sql`
- Modify: `internal/db/migration_internal_test.go` (new test), `Makefile` (`test-go` target)

**Interfaces:**
- Today's tables this migration changes:
  ```sql
  CREATE TABLE syncs (
      id          INTEGER PRIMARY KEY,
      started_at  TEXT NOT NULL,
      ended_at    TEXT,                 -- NULL until the sync ends
      duration_ms BIGINT,
      trigger     TEXT NOT NULL,
      from_day    TEXT NOT NULL DEFAULT '',
      to_day      TEXT NOT NULL DEFAULT '',
      activities  INTEGER NOT NULL DEFAULT 0,
      health_days INTEGER NOT NULL DEFAULT 0,
      splits      INTEGER NOT NULL DEFAULT 0,
      outcome     TEXT NOT NULL DEFAULT '',
      error_id    BIGINT REFERENCES errors (id)
  );
  CREATE INDEX syncs_started_at ON syncs (started_at);
  CREATE TABLE sync_progress (id INTEGER PRIMARY KEY CHECK (id = 1), backfill_from TEXT NOT NULL, activities_done_to TEXT NOT NULL, health_done_to TEXT NOT NULL, last_sync_at TEXT NOT NULL); -- plus last_sync_end from 00004
  CREATE TABLE sync_failures (item TEXT PRIMARY KEY, attempts INTEGER NOT NULL, reason TEXT NOT NULL);
  CREATE TABLE refused_health_types (type TEXT PRIMARY KEY, from_day TEXT NOT NULL);
  ```
- Tables after the migration:
  ```sql
  -- syncs renamed; one new column (catchup); every other column unchanged.
  CREATE TABLE sync_log (
      id          INTEGER PRIMARY KEY,
      started_at  TEXT NOT NULL,
      ended_at    TEXT,                          -- NULL: not finished
      duration_ms BIGINT,
      trigger     TEXT NOT NULL,                 -- server_start, app_open, timer, refresh, new_chat, throttle_retry, fetch_history
      from_day    TEXT NOT NULL DEFAULT '',      -- left at default by the new code
      to_day      TEXT NOT NULL DEFAULT '',      -- left at default by the new code
      activities  INTEGER NOT NULL DEFAULT 0,    -- left at default by the new code
      health_days INTEGER NOT NULL DEFAULT 0,    -- left at default by the new code
      splits      INTEGER NOT NULL DEFAULT 0,    -- left at default by the new code
      outcome     TEXT NOT NULL DEFAULT '',      -- done, failed, stopped_by_user
      error_id    BIGINT REFERENCES errors (id),
      catchup     BOOLEAN NOT NULL DEFAULT FALSE -- new
  );
  CREATE INDEX sync_log_started_at ON sync_log (started_at); -- was syncs_started_at

  CREATE TABLE sync_log_detail (
      sync_id   BIGINT NOT NULL REFERENCES sync_log (id),
      item_type TEXT NOT NULL,                   -- sleep, daily, hrv, vo2max, activities
      success   BOOLEAN NOT NULL DEFAULT FALSE,
      retry     BOOLEAN NOT NULL DEFAULT FALSE,
      PRIMARY KEY (sync_id, item_type)
  );

  CREATE TABLE fetch_history (
      item_type  TEXT PRIMARY KEY,               -- one row per item type
      from_day   TEXT NOT NULL,                  -- start date picked, YYYY-MM-DD
      to_day     TEXT NOT NULL,                  -- day the fetch history was asked, YYYY-MM-DD
      checkpoint TEXT NOT NULL                   -- first day not stored yet, YYYY-MM-DD
  );
  -- dropped: sync_progress, sync_failures, refused_health_types
  ```
- Test helper already in `internal/db/migration_internal_test.go`: `func openAtVersion(t *testing.T, version int64) *sql.DB` (opens a temp SQLite file and migrates up to `version`); `func newProvider(conn *sql.DB) (*goose.Provider, error)`.

- [ ] **Step 1: Write the failing test** `TestMigrationSyncLog`: `conn := openAtVersion(t, 11)`; insert `INSERT INTO syncs (started_at, trigger) VALUES ('2026-12-18T08:00:00.000000000Z', 'app_open')`; migrate up with `newProvider(conn)` + `provider.Up`; assert `SELECT trigger, catchup FROM sync_log` → `("app_open", false)`; `INSERT INTO sync_log_detail (sync_id, item_type) VALUES (1, 'sleep')` and `INSERT INTO fetch_history VALUES ('sleep', '2026-01-01', '2026-12-18', '2026-01-01')` succeed; `SELECT 1 FROM syncs`, `sync_progress`, `sync_failures`, `refused_health_types` each fail with an error containing `no such table`.
- [ ] **Step 2: Run** `go test ./internal/db -run TestMigrationSyncLog` → FAIL (no version 12).
- [ ] **Step 3: Write** `00012_sync_log.sql`, `-- +goose Up` only (as `00011_kind_to_type.sql`). Header comment: why, and the design doc path. Statements: `ALTER TABLE syncs RENAME TO sync_log;` `ALTER TABLE sync_log ADD COLUMN catchup BOOLEAN NOT NULL DEFAULT FALSE;` `DROP INDEX syncs_started_at;` `CREATE INDEX sync_log_started_at ON sync_log (started_at);` the two `CREATE TABLE`s above; `DROP TABLE sync_progress;` `DROP TABLE sync_failures;` `DROP TABLE refused_health_types;`.
- [ ] **Step 4: Run** `go test ./internal/db` → PASS.
- [ ] **Step 5: Makefile.** Today's line: `@go tool gotestsum --format testname -- -count=1 -race -cover ./... | awk …`. Replace `./...` with `$$(go list ./... | grep -v /internal/garminsync)`; comment above the target: `# internal/garminsync stays only for comparison with internal/syncer; its tests are not run.` Run `make test-go` → PASS, no `internal/garminsync` line in the output.
- [ ] **Step 6: Commit** `feat(db): sync_log, sync_log_detail and fetch_history tables`.

### Task 2: Sync log queries and day helpers

**Files:**
- Create: `internal/syncer/log_queries.go`, `internal/syncer/days.go`, `internal/syncer/log_queries_internal_test.go`, `internal/syncer/days_internal_test.go`, `internal/syncer/helpers_test.go`

**Interfaces:**
- Test helpers in `helpers_test.go` (package `syncer`):
  ```go
  func testZone() *time.Location { return time.FixedZone("test", 2*3600) } // UTC+2
  func openTestDB(t *testing.T) *db.DB // db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), testZone()); t.Cleanup closes it
  func localTime(day string, clock string) time.Time // "2026-12-18", "08:00" → that instant in testZone()
  ```
- `days.go`:
  ```go
  // dayOf returns moment's calendar day in location, as midnight UTC (a day value, not an instant).
  func dayOf(moment time.Time, location *time.Location) time.Time {
      year, month, dayOfMonth := moment.In(location).Date()
      return time.Date(year, month, dayOfMonth, 0, 0, 0, 0, time.UTC)
  }
  func formatDay(day time.Time) string                         // day.Format(time.DateOnly)
  func parseDay(value string) (time.Time, error)               // time.Parse(time.DateOnly, value)
  func dayStart(day time.Time, location *time.Location) time.Time // the instant of local midnight of day
  func monthEnd(day time.Time) time.Time                       // last day of day's month
  ```
- `log_queries.go`:
  ```go
  // Sync outcomes (sync_log.outcome).
  const (
      outcomeDone    = "done"            // every detail row succeeded
      outcomeFailed  = "failed"          // a row failed, or the sync was interrupted
      outcomeStopped = "stopped_by_user"
  )
  type result struct {
      success bool
      retry   bool
  }
  // startSync adds one sync_log row (started_at = at, trigger, catchup) and one
  // sync_log_detail row (false, false) per item type, in one transaction.
  func startSync(ctx context.Context, database *db.DB, trigger string, catchup bool, at time.Time, itemTypes []string) (int64, error)
  func setResult(ctx context.Context, database *db.DB, syncID int64, itemType string, outcome result) error
  // retryFailed sets retry = true on every row of syncID with success = false.
  func retryFailed(ctx context.Context, database *db.DB, syncID int64) error
  // finishSync sets ended_at = at, duration_ms = at - started_at, outcome, error_id (NULL when 0).
  func finishSync(ctx context.Context, database *db.DB, syncID int64, outcome string, at time.Time, errorID int64) error
  // getPreviousSync returns the newest sync_log row (by id). Replaces garminsync's GetOpenSyncs: only one run exists at a time.
  func getPreviousSync(ctx context.Context, database *db.DB) (id int64, ended bool, found bool, err error)
  type typeHistory struct {
      lastCatchup         time.Time // started_at of the newest catch-up sync where this type has success = true; zero if none
      permanentFailsToday int       // this type's catch-up rows started at or after dayStart, newest first, counted while (false, false); stops at the first other row
  }
  func getTypeHistory(ctx context.Context, database *db.DB, itemType string, dayStart time.Time) (typeHistory, error)
  type lastSync struct {
      id    int64
      endAt time.Time // ended_at of the newest ended sync whose detail rows all succeeded; zero if none
      done  bool      // the newest sync ended and all its detail rows succeeded
  }
  func getLastSync(ctx context.Context, database *db.DB) (lastSync, error) // id = newest sync's id, 0 if none
  ```

- [ ] **Step 1: Write failing tests:**
  - `TestDayHelpers`: `dayOf(localTime("2026-12-18","01:30"), testZone())` = `2026-12-18`; `dayStart(2026-12-18, testZone())` = `2026-12-17T22:00:00Z`; `monthEnd(2026-02-10)` = `2026-02-28`, `monthEnd(2024-02-10)` = `2024-02-29`.
  - `TestStartSyncAddsDetailRows`: `startSync(ctx, database, "app_open", true, at, []string{"activities","sleep"})` → one `sync_log` row with `catchup = true`, `started_at = db.FormatTime(at)`; two detail rows `(false, false)`.
  - `TestRetryFailedKeepsSuccesses`: `activities` set `(true,false)`, `sleep` left; `retryFailed` → `activities (true,false)`, `sleep (false,true)`.
  - `TestFinishSync`: `ended_at`, `duration_ms` = 90000 for a 90 s sync, `outcome`, `error_id` NULL for 0.
  - `TestTypeHistory`: catch-up at yesterday 07:00 with sleep `(true,false)`; catch-ups today 08:00, 09:00, 10:00 with sleep `(false,false)` → `lastCatchup` = yesterday 07:00, `permanentFailsToday` = 3. Same but 09:00 is `(false,true)` → `permanentFailsToday` = 1. A non-catch-up sync between them doesn't change either value.
  - `TestTypeHistoryLocalDay`: a catch-up at `2026-12-17T23:30:00Z` (01:30 on Dec 18 in UTC+2) with sleep `(false,false)` counts for `dayStart(2026-12-18, testZone())`.
  - `TestLastSync`: no rows → `{0, zero, false}`; newest sync not ended → `done = false`; ended with one failed row → `done = false`, `endAt` = the earlier all-success sync's end; all succeeded → `done = true`, `endAt` = its `ended_at`.
  - `TestPreviousSync`: no rows → `found = false`; newest open → `found = true, ended = false`.
- [ ] **Step 2: Run** `go test ./internal/syncer` → FAIL (undefined).
- [ ] **Step 3: Implement** the functions above.
- [ ] **Step 4: Run** `go test ./internal/syncer` → PASS.
- [ ] **Step 5: Commit** `feat(syncer): sync log queries`.

### Task 3: The planner

**Files:**
- Create: `internal/syncer/plan.go`, `internal/syncer/plan_internal_test.go`

**Interfaces:**
- Consumes: `typeHistory`, `dayOf` (Task 2).
- Produces:
  ```go
  const typeActivities = "activities"
  var itemTypes = []string{health.TypeSleep, health.TypeDaily, health.TypeHRV, health.TypeVO2Max, typeActivities} // health first, activities last
  const maxPermanentFails = 3
  type job struct {
      itemType string
      from, to time.Time // days, as dayOf returns them; both included
      catchup  bool
  }
  // planJobs decides this sync's work, in itemTypes order. today is the local
  // day the sync started on; hrvToday reports whether health_days has hrv for today.
  func planJobs(today time.Time, location *time.Location, histories map[string]typeHistory, hrvToday bool) []job
  ```
- Rules, per type:
  - `lastCatchup` zero → no job (fresh install, or fetch history not finished).
  - `dayOf(lastCatchup, location)` before `today` (no successful catch-up today): `permanentFailsToday >= maxPermanentFails` → no job; else job `{from: dayOf(lastCatchup, location), to: today, catchup: true}`.
  - Caught up today: `activities`, `sleep`, `daily` → `{today, today, false}`; `hrv` → that job only when `!hrvToday`; `vo2max` → no job.

- [ ] **Step 1: Write the failing table test** `TestPlanJobs`, today = 2026-12-18, cases:
  - fresh install (all zero) → no jobs;
  - all caught up yesterday 07:00 → 5 jobs `{2026-12-17, 2026-12-18, true}`;
  - all caught up today, `hrvToday = false` → sleep, daily, hrv, activities `{2026-12-18, 2026-12-18, false}`;
  - all caught up today, `hrvToday = true` → sleep, daily, activities only;
  - sleep last caught up yesterday with `permanentFailsToday = 3`, others today → no sleep job;
  - same with `permanentFailsToday = 2` → sleep `{2026-12-17, 2026-12-18, true}`, others today-only;
  - last catch-up 2026-12-14 → ranges start 2026-12-14.
- [ ] **Step 2: Run** `go test ./internal/syncer -run TestPlanJobs` → FAIL. **Step 3: Implement.** **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat(syncer): plan which types a sync fetches`.

### Task 4: Fetchers and failures

**Files:**
- Create: `internal/syncer/activities.go`, `internal/syncer/health.go`, `internal/syncer/failures.go`, `activities_internal_test.go`, `health_internal_test.go`, `failures_internal_test.go`; add `fakeGarmin` to `helpers_test.go`.

**Interfaces:**
- Consumes: Shared definitions (activities, health, Garmin errors); `errorlog`:
  ```go
  // internal/errorlog: table
  // errors (id INTEGER PRIMARY KEY, at TEXT NOT NULL, type TEXT NOT NULL, link_id BIGINT,
  //         tool_name TEXT NOT NULL DEFAULT '', code TEXT NOT NULL DEFAULT '',
  //         message TEXT NOT NULL DEFAULT '', detail TEXT NOT NULL DEFAULT '')
  type Error struct {
      ID       int64
      At       time.Time
      Type     string // "tool", "model", "sync" or "embedding"
      Code     string
      Message  string
      Detail   string // free text (JSON for sync errors); never read by SQL
      ToolName string
      LinkID   int64  // the sync id for sync errors; 0 = none
  }
  type Querier interface { /* *sql.DB or *sql.Tx */ }
  func Add(ctx context.Context, querier Querier, record Error) (int64, error)
  ```
- Test fake in `helpers_test.go`, implementing `garminconnector.Garmin` (shape taken from `internal/garminsync/helpers_test.go:44-200`):
  ```go
  type call struct {
      Method   string // "Activities", "Series", "Dailies", "Sleep", "HRV", "VO2Max"
      From, To string // YYYY-MM-DD; empty for Series
      ID       int64  // Series only
  }
  type fakeActivity struct {
      ID        int64
      TypeKey   string
      Day       string // local start day, YYYY-MM-DD
      DistanceM float64
      DurationS float64
  }
  type fakeGarmin struct {
      t          *testing.T
      requests   atomic.Int64
      mutex      sync.Mutex
      activities map[int64]fakeActivity
      healthDays map[string][]string // health type → days that have data
      calls      []call
      hook       func(ctx context.Context, made call) error // runs first; a non-nil error is returned as Garmin's
  }
  func newFakeGarmin(t *testing.T) *fakeGarmin
  func (fake *fakeGarmin) callsOf(method string) []call
  ```
- Produces:
  ```go
  // run holds what one sync or fetch history needs; the worker creates it (Task 5).
  type run struct {
      database *db.DB
      garmin   garminconnector.Garmin
      location *time.Location
      log      *slog.Logger
      now      func() time.Time
      syncID   int64
  }
  // fetchActivities lists [from, to] and stores it. deleteMissing (catch-up and
  // fetch history): ReplaceBetween; else Upsert each. Then, for each activity in
  // the list, splits are fetched when activities.NeedsSplits says so: a run with
  // no splits and no no-splits mark. That covers a new run, a changed run (Upsert
  // clears its splits) and a run whose splits failed before (owner, 2026-12-18).
  // ErrNoDistance → MarkNoSplits. A failed splits
  // request goes through failed and the loop goes on; the collected errors come
  // back joined (errors.Join). A throttle, 401 or 403 returns at once.
  func (run *run) fetchActivities(ctx context.Context, from, to time.Time, deleteMissing bool) error
  // fetchHealth: one health.FetchDays call, then UpsertDay for each day. Any error goes through failed.
  func (run *run) fetchHealth(ctx context.Context, healthType string, from, to time.Time) error

  var (
      errThrottled   = errors.New("throttled by Garmin")          // wraps garminconnect.ErrRateLimited
      errKeyRejected = errors.New("garmin rejected the API key")  // wraps auth.ErrInvalidKey
      errForbidden   = errors.New("garmin denied access to data") // wraps garminconnect.ErrForbidden
  )
  // Error codes (errors.code) for sync errors.
  const (
      codeThrottled        = "throttled"
      codeKeyRejected      = "key_rejected"
      codePermissionsError = "permissions_error"
      codeFailed           = "failed"      // any other Garmin error
      codeStore            = "store"       // a database write failed
      codeInterrupted      = "interrupted" // the previous sync never ended (restart)
  )
  // syncErrorDetail is errors.detail for sync errors, as JSON.
  type syncErrorDetail struct {
      ItemType      string `json:"item_type"`
      ActivityID    int64  `json:"activity_id,omitempty"` // splits failures
      RequestsSoFar int    `json:"requests_so_far"`       // garmin.RequestCount()
  }
  // failed writes one errors row (At run.now(), Type "sync", LinkID run.syncID,
  // the code for err, Message err.Error(), Detail syncErrorDetail) and returns
  // errThrottled, errKeyRejected or errForbidden joined with err when it is
  // one of those, err otherwise.
  func (run *run) failed(ctx context.Context, itemType string, activityID int64, err error) error
  ```
  Changes from today's `garminsync` detail (`{"phase", "item", "attempt", "requests_so_far"}`): `phase`/`item`/`attempt` go (no per-item tracking); `item_type` and `activity_id` take their place.

- [ ] **Step 1: Write failing tests:**
  - `TestFetchActivitiesStoresRunWithSplits`: one new run → stored, splits stored, `len(fake.callsOf("Series")) == 1`.
  - `TestFetchActivitiesSkipsUnchangedSplits`: same run fetched twice unchanged → one `Series` call in total; distance changed on the second fetch → two.
  - `TestFetchActivitiesRetriesMissingSplits`: the first `Series` fails; fetching the same unchanged run again → `Series` is called again and the splits are stored.
- New in `internal/activities/splits.go` (+ test `TestNeedsSplits`): `func NeedsSplits(ctx context.Context, database *db.DB, activityID int64) (bool, error)` — true for a stored run with no splits and no no-splits mark; false for a non-run, a run with splits, a run marked no-splits, or an unknown ID.
  - `TestFetchActivitiesGoesOnAfterSplitFailure`: two runs; the first `Series` returns a plain error → the second run's splits are stored, the returned error is non-nil, one `errors` row with `link_id` = sync id, `code = "failed"`, detail `activity_id` = the first run.
  - `TestFetchActivitiesStopsOnThrottle`: first `Series` returns `garminconnect.ErrRateLimited` → `errors.Is(err, errThrottled)`, the second `Series` not called, one `errors` row `code = "throttled"`.
  - `TestFetchActivitiesDeletesOnlyOnCatchUp`: a stored activity missing from Garmin's list → deleted with `deleteMissing = true`, kept with `false`.
  - `TestFetchHealthUpserts`: sleep days 12-17 and 12-18 → two `health_days` rows.
  - `TestFetchHealthForbidden`: `garminconnect.ErrForbidden` → `errors.Is(err, errForbidden)`, one `errors` row `code = "permissions_error"`.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4: Run** `go test ./internal/syncer` → PASS.
- [ ] **Step 5: Commit** `feat(syncer): fetch activities and health types`.

### Task 5: The worker and one sync

**Files:**
- Create: `internal/syncer/worker.go`, `internal/syncer/sync.go`, `internal/syncer/worker_internal_test.go`
- Modify: `internal/health/health_queries.go` (+ test in `health_queries_test.go`)

**Interfaces:**
- Consumes: Tasks 2–4.
- New in `internal/health/health_queries.go`: `func HasDay(ctx context.Context, database *db.DB, healthType, day string) (bool, error)` (a row in `health_days` for that type and day). Built in Task 4, whose tests use it (`TestHasDay` is there).
- Produces:
  ```go
  // Worker states (Status.State).
  const (
      StateNotConnected     = "not_connected"     // no Garmin key configured
      StateIdle             = "idle"              // no run going; takes a request
      StateSyncing          = "syncing"           // a sync or fetch history runs
      StateThrottled        = "throttled"         // waiting until Status.RetryAt
      StateKeyRejected      = "key_rejected"      // 401; stopped until restart
      StatePermissionsError = "permissions_error" // 403; stopped until restart
  )
  // Triggers (sync_log.trigger).
  const (
      triggerServerStart  = "server_start"
      triggerAppOpen      = "app_open"
      triggerTimer        = "timer"
      triggerRefresh      = "refresh"
      triggerNewChat      = "new_chat"
      triggerThrottleRetry = "throttle_retry"
      triggerFetchHistory = "fetch_history"
  )
  const throttleWait = 5 * time.Minute
  // Status is the worker's state, for the sync-status route and for chat.
  type Status struct {
      State        string
      RetryAt      time.Time // while throttled
      LastSyncAt   time.Time // lastSync.endAt
      LastSyncID   int64     // lastSync.id
      LastSyncDone bool      // lastSync.done
  }
  type Worker struct {
      database *db.DB
      garmin   garminconnector.Garmin
      location *time.Location
      log      *slog.Logger
      now      func() time.Time
      requests chan request // capacity 1
      mutex    sync.Mutex   // guards state, retryAt, running, stopRun
      state    string
      retryAt  time.Time
      running  bool
      stopRun  context.CancelFunc
  }
  type request struct {
      trigger string
      history *historyRequest // nil for a normal sync (Task 6)
  }
  func newWorker(database *db.DB, garmin garminconnector.Garmin, location *time.Location, log *slog.Logger, now func() time.Time) *Worker // nil garmin → StateNotConnected
  // run closes an unfinished previous sync, syncs with trigger server_start,
  // then handles one request at a time until ctx ends. With StateNotConnected it only waits for ctx.
  func (worker *Worker) run(ctx context.Context)
  // Sync asks for a sync. Ignored unless the state is idle, or throttled with RetryAt passed.
  func (worker *Worker) Sync(trigger string)
  // Stop ends the running sync or fetch history. During a throttle wait it does
  // nothing: the worker still runs its throttle_retry sync (owner, 2026-12-18).
  func (worker *Worker) Stop()
  func (worker *Worker) Status(ctx context.Context) Status
  // executeSync is one normal sync (sync.go).
  func (worker *Worker) executeSync(ctx context.Context, trigger string)
  ```
- `executeSync`:
  1. `today := dayOf(now(), location)`, read once.
  2. `getTypeHistory` per item type with `dayStart(today, location)`; `health.HasDay(ctx, database, "hrv", formatDay(today))`; `planJobs`.
  3. No jobs → no row; state idle.
  4. `startSync(trigger, catchup = any job is a catch-up, now(), the jobs' item types)`; `garmin.ResetRequestCount()`.
  5. Each job in `itemTypes` order (health types first, activities last): `fetchHealth(job.itemType, from, to)` for a health type, `fetchActivities(from, to, deleteMissing = job.catchup)` for activities; `nil` → `setResult(true,false)`; other errors leave `(false,false)` and the next job runs.
  6. `errThrottled` → `retryFailed`, `finishSync(outcomeFailed)`, state throttled with `RetryAt = now + throttleWait`; after the wait the worker runs a sync itself with `triggerThrottleRetry`.
  7. `errKeyRejected` / `errForbidden` → `finishSync(outcomeFailed, the errors row id)`, state `key_rejected` / `permissions_error`; later `Sync` calls do nothing until restart.
  8. Stop (the run's context cancelled by `Stop`) → `retryFailed`, `finishSync(outcomeStopped)`, state idle.
  9. Otherwise `finishSync(outcomeDone)` if every row succeeded, else `outcomeFailed`; state idle.
- Startup (`run`): `getPreviousSync`; found and not ended → `retryFailed`, `errorlog.Add` with `code = "interrupted"`, `finishSync(outcomeFailed, that id)`.

- [ ] **Step 1: Write failing tests** (fake Garmin, fake clock `now`, zone `testZone()`):
  - `TestJobOrder`: a catch-up of all 5 types calls Sleep, Dailies, HRV, VO2Max, then Activities, in that order.
  - `TestFirstSyncOfDayCatchesUp`: a catch-up row yesterday 07:00 with every type `(true,false)` → a sync at 08:00 today adds one `sync_log` row `catchup = true`, asks Garmin for 2026-12-17..2026-12-18 for each of the 5 types, all detail rows `(true,false)`, outcome `done`.
  - `TestLaterSyncIsTodayOnly`: after that, a second sync asks only 2026-12-18 for Activities, Sleep, Dailies and HRV (no hrv day stored); row `catchup = false`.
  - `TestFailedTypeRetriedThenSkipped`: Sleep returns a plain error on 3 syncs today → the 4th sync makes no Sleep call; the next day Sleep is asked from 2026-12-17 (its last success).
  - `TestThrottleMarksRetryAndRestarts`: Sleep returns `ErrRateLimited` → Sleep's row and the rows after it `(false,true)`, state `throttled`, `Sync("refresh")` before `RetryAt` starts nothing; advancing the clock past `RetryAt` → a sync with trigger `throttle_retry` runs.
  - `TestForbiddenStopsUntilRestart`: Sleep returns `ErrForbidden` → state `permissions_error`; a later `Sync` makes no Garmin call.
  - `TestKeyRejectedStopsUntilRestart`: `auth.ErrInvalidKey` → state `key_rejected`.
  - `TestStopMarksRetry`: `Stop` during activities (fake `hook` blocks until ctx ends) → unfinished rows `(false,true)`, outcome `stopped_by_user`, state idle.
  - `TestRestartClosesUnfinishedSync`: an open `sync_log` row with a `(false,false)` detail row → on `run`, the row gets `ended_at`, outcome `failed`, detail `(false,true)`, one `errors` row `code = "interrupted"`; then a `server_start` sync row follows.
  - `TestFreshInstallDoesNothing`: no catch-up row ever → no `sync_log` row, no Garmin call.
  - `TestTodayFixedAtStart`: the clock moves from 23:59 to 00:01 during the sync → every job keeps the start day.
  - `TestStatusLastSync`: `LastSyncDone`, `LastSyncID`, `LastSyncAt` match `getLastSync`.
  - `TestHasDay` in `internal/health`: done in Task 4.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4: Run** `go test -race ./internal/syncer ./internal/health` → PASS.
- [ ] **Step 5: Commit** `feat(syncer): worker runs one sync at a time`.

### Task 6: Fetch history

**Files:**
- Create: `internal/syncer/history.go`, `internal/syncer/history_queries.go`, `internal/syncer/history_internal_test.go`; modify `worker.go`.

**Interfaces:**
- Consumes: Tasks 2, 4, 5.
- Produces:
  ```go
  var (
      errHistoryRunning  = errors.New("a fetch history is already running")
      errNothingToResume = errors.New("there is no fetch history to resume")
      // The worker can't take a run now (owner, 2026-12-18).
      errHistoryThrottled   = errors.New("garmin throttled the last run; try again after the retry time")
      errHistoryKeyRejected = errors.New("garmin rejected the API key")
      errHistoryForbidden   = errors.New("garmin denied access to data")
      errNotConnected       = errors.New("no garmin key is configured")
      errSyncQueued         = errors.New("a sync is waiting to start")
  )
  type historyRequest struct {
      from   time.Time // ignored when resume
      resume bool
  }
  // FetchHistory queues a fetch history run (trigger "fetch_history") under the one-run-at-a-time rule.
  // errHistoryRunning while any run is going; errHistoryThrottled while throttled before
  // RetryAt; errHistoryKeyRejected / errHistoryForbidden in those states; errNotConnected
  // with no key; errSyncQueued while a normal sync request waits in the queue. resume = false: replaces the fetch_history rows
  // (from_day = from, to_day = today, checkpoint = from). resume = true: errNothingToResume when
  // fetch_history has no rows; otherwise goes on from the checkpoints.
  func (worker *Worker) FetchHistory(from time.Time, resume bool) error
  type historyRow struct {
      itemType   string
      from       time.Time
      to         time.Time
      checkpoint time.Time
  }
  func startFetchHistory(ctx context.Context, database *db.DB, from, to time.Time) error // deletes all rows, adds one per itemTypes entry
  func getHistory(ctx context.Context, database *db.DB) ([]historyRow, error)      // in itemTypes order
  func setCheckpoint(ctx context.Context, database *db.DB, itemType string, checkpoint time.Time) error
  // finishFetchHistory, in one transaction: adds a sync_log row (trigger "fetch_history", catchup = true,
  // started_at = ended_at = dayStart(to, location), outcome "done") with a (true,false) detail row per
  // item type, then deletes every fetch_history row.
  func finishFetchHistory(ctx context.Context, database *db.DB, to time.Time, location *time.Location) error
  // executeFetchHistory is one fetch history run: a sync_log row (catchup = false, trigger fetch_history) with a
  // detail row per type not finished, then the month walk.
  func (worker *Worker) executeFetchHistory(ctx context.Context, request historyRequest)
  ```
- The sync doesn't know about fetch history (owner, 2026-12-18): `executeSync` reads only `sync_log` / `sync_log_detail`. When a fetch history finishes, `finishFetchHistory` adds the sync rows the sync needs. After a stop, a throttle or a restart, a fetch history starts again only through `FetchHistory(_, true)`: nothing restarts it by itself, not even the throttle wait. A later page will tell the user the history fetch isn't complete (not part of this plan).
- Month walk, per type in `itemTypes` order (health types first, activities last): from `checkpoint` to `min(monthEnd(checkpoint), end)`, fetch (`fetchHealth` for a health type, `fetchActivities(…, deleteMissing = true)` for activities), then `setCheckpoint` to the next day; repeat until past `end`. `end` = today for `activities`, `to_day` for health types. A failed month stops that type (its row stays false) and the walk goes on to the next type. Throttle, 401, 403 and stop behave as in Task 5, except that a throttle doesn't schedule a new run. Every type past its end → `setResult` for each, `finishSync`, `finishFetchHistory`.

- [ ] **Step 1: Write failing tests:**
  - `TestFetchHistoryWalksMonths`: from 2026-10-15, today 2026-12-18 → each health type, in order sleep, daily, hrv, vo2max, asked for 10-15..10-31, 11-01..11-30, 12-01..12-18 (up to `to_day`); then Activities the same months up to today; every health call comes before the first Activities call; then one `sync_log` row with `trigger = "fetch_history"`, `catchup = true`, `started_at` = `dayStart(2026-12-18)`, all detail rows `(true,false)`; `fetch_history` empty.
  - `TestFetchHistoryResumesAfterStop`: `Stop` while Activities asks for December → activities `checkpoint` = 2026-12-01, the run's open rows `(false,true)`; `FetchHistory(time.Time{}, true)` asks Activities from 12-01, not 10-15.
  - `TestFetchHistoryRefusesSecond`: `FetchHistory` while a run is going → `errHistoryRunning`.
  - `TestFetchHistoryResumeWithNothing`: `FetchHistory(time.Time{}, true)` with no rows → `errNothingToResume`.
  - `TestFetchHistoryRefusedByState`: throttled before `RetryAt` → `errHistoryThrottled`; `key_rejected` → `errHistoryKeyRejected`; `permissions_error` → `errHistoryForbidden`; not connected → `errNotConnected`; a queued `Sync` request → `errSyncQueued`. No `fetch_history` row is written in any of them.
  - `TestFetchHistoryNotRestartedByItself`: Sleep throttled in November → state `throttled`; after `RetryAt` passes, no new run starts by itself; `FetchHistory(_, true)` goes on from sleep's checkpoint.
  - `TestSyncIgnoresUnfinishedHistory`: with `fetch_history` rows and no catch-up row, `Sync("refresh")` makes no Garmin call.
  - `TestFetchHistoryFailedTypeGoesOn`: Sleep's November fails → sleep's checkpoint stays 2026-11-01, Dailies still walks to the end; no catch-up row is added.
  - `TestNextSyncAfterHistory`: after `finishFetchHistory` on 2026-12-18, a sync on 2026-12-19 catches up each type from 2026-12-18.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4: Run** `go test -race ./internal/syncer` → PASS.
- [ ] **Step 5: Commit** `feat(syncer): fetch history by calendar month`.

### Task 7: Feature, routes and wiring

**Files:**
- Create: `internal/syncer/feature.go`, `internal/syncer/routes.go`, `internal/syncer/routes_test.go`
- Modify: `internal/server/utils.go`, `internal/server/utils_test.go`, `cmd/vibe-training/main.go`, `cmd/vibe-training/main_test.go`, `internal/chats/service.go`, `internal/chats/turn.go`, `internal/chats/routes_live_test.go`, `internal/chats/helpers_test.go`

**Interfaces:**
- Produces:
  ```go
  type Feature struct {
      worker     *Worker
      stopWorker context.CancelFunc
      workerDone sync.WaitGroup
  }
  // Start creates the worker and runs worker.run in one goroutine. A nil garmin means no key: not_connected.
  func Start(env llmtools.Env, _ llmconnector.Model, garmin garminconnector.Garmin) *Feature
  // Shutdown cancels the worker's context and waits for run to return; call it before the database closes.
  func (feature *Feature) Shutdown()
  func (feature *Feature) Status(ctx context.Context) Status
  func (feature *Feature) Routes() map[string]http.HandlerFunc
  ```
- New in `internal/server/utils.go`: `func WriteErrorCode(writer http.ResponseWriter, status int, code, message string)` answers `{"error": message, "code": code}`.
- Routes (changes from `internal/garminsync/routes.go` noted):

  | Route | Body | Answer |
  |---|---|---|
  | `GET /api/data/sync-status` | — | 200 `{"state": string, "retryAt": RFC3339 \| null, "lastSyncAt": RFC3339 \| null}` (dropped: `skippedItems`, `unavailable`, `historyFrom`) |
  | `POST /api/data/sync` | `{"trigger": "app_open" \| "timer" \| "refresh" \| "new_chat"}` | 204; other trigger → 400 `{"error": "unknown trigger"}` (unchanged) |
  | `POST /api/data/sync/stop` | — | 204 (unchanged) |
  | `POST /api/data/fetch-history` (new; replaces `POST /api/data/fetch-year`) | `{"from": "YYYY-MM-DD", "resume": bool}` | 202. `resume = false` with a missing, malformed or after-today `from` → 400 `{"error": "bad date", "code": "bad_date"}` (code added, owner 2026-12-18: the page shows the server's "bad date"; today is accepted). `errHistoryRunning` → 409 `{"error": "a fetch history is already running", "code": "history_running"}`. `errNothingToResume` → 409 `{"error": "there is no fetch history to resume", "code": "nothing_to_resume"}`. Owner, 2026-12-18: `errHistoryThrottled` → 409 code `throttled`; `errHistoryKeyRejected` → 401 code `key_rejected`; `errHistoryForbidden` → 403 code `permissions_error`; `errNotConnected` → 401 code `not_connected`; `errSyncQueued` → 409 code `sync_queued`; each `error` is the Go error's text; no `retry_at` in the body (owner). |
- `main.go`: today `garminSync := garminsync.Start(env, model, garmin)` (line 100), passed to `chats.Start(env, model, garmin, waker, garminSync, tools)` and to the server's feature list and shutdown. Replace with `syncer.Start(env, model, garmin)` in the same spots.
- `internal/chats/service.go`: today `type SyncState interface { Status(ctx context.Context) garminsync.Status }`; becomes `syncer.Status`. Chat reads `status.LastSyncID` (saved as `messages.sync_id`) and `status.LastSyncDone` (the "data fresh" flag); same field names, so only the import changes. Test fakes in `routes_live_test.go` (`idleSync`) and `helpers_test.go` return `syncer.Status{State: syncer.StateIdle}`.
- `cmd/vibe-training/main_test.go` `TestStartFeaturesServesEveryRoute`: remove `"POST /api/data/fetch-year"`, add `"POST /api/data/fetch-history"`; `"GET /api/data/sync-status"`, `"POST /api/data/sync"`, `"POST /api/data/sync/stop"` stay.

- [ ] **Step 1: Write failing tests:** `TestWriteErrorCode` (body and status); `TestSyncStatusRoute` (keys `state`, `retryAt`, `lastSyncAt` only); `TestSyncRouteRejectsUnknownTrigger`; `TestFetchHistoryRoute` (202; then 409 code `history_running`; `resume: true` with nothing to resume → 409 code `nothing_to_resume`; `resume: true` without `from` → 202; each refused state → its status and code); `TestFetchHistoryRouteBadDate` (missing, `"2026-13-01"`, tomorrow → 400 `bad date`).
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement**, rewire `main.go` and `internal/chats` (import swap only).
- [ ] **Step 4: Run** `make lint && make test-go` → PASS; `grep -rn garminsync cmd internal --include='*.go' | grep -v '^internal/garminsync/'` → no output.
- [ ] **Step 5: Commit** `feat(syncer): routes, and wire syncer in place of garminsync`.

### Task 8: Data page

**Files:**
- Modify: `web/src/api/data.ts`, `web/src/features/data/DataPage.tsx`, `DataPage.test.tsx`, `ActivityList.tsx`, `useStatus.ts`, `format.ts` (+ their tests)
- Delete: `web/src/features/data/StatusPanel.tsx`

**Interfaces:**
- Consumes: the Task 7 routes.
- `web/src/api/data.ts` today:
  ```ts
  export const syncStates = ["not_connected", "key_rejected", "syncing", "throttled", "up_to_date", "idle"] as const;
  export type Status = {
    state: SyncState;
    retryAt: string | null;
    lastSyncAt: string | null;
    skippedItems: number;
    unavailable: string[];
    counts: Record<string, number>;
    health: Record<string, number>;
    splits: { done: number; total: number };
    historyFrom: string;
  };
  export function getStatus(): Promise<Status> // GET /api/data/status — no such route on this branch since 0295266
  export type SyncTrigger = "app_open" | "timer" | "refresh" | "new_chat";
  export async function sync(trigger: SyncTrigger): Promise<void> // POST /api/data/sync {trigger}
  export async function stopSync(): Promise<void>                // POST /api/data/sync/stop
  ```
- After:
  ```ts
  export const syncStates = ["not_connected", "idle", "syncing", "throttled", "key_rejected", "permissions_error"] as const; // up_to_date goes
  export type Status = {
    state: SyncState;
    retryAt: string | null;
    lastSyncAt: string | null;
  };
  export function getStatus(): Promise<Status> // GET /api/data/sync-status
  export class FetchHistoryError extends Error { code: "history_running" | "nothing_to_resume" | "throttled" | "key_rejected" | "permissions_error" | "not_connected" | "sync_queued" }
  export async function fetchHistory(from: string, resume: boolean): Promise<void> // POST /api/data/fetch-history {from, resume}; 409 → throws FetchHistoryError with the server's message and code
  ```
- `ActivityList` props today, query key `activitiesKey(lastSyncAt, stored)`:
  ```ts
  type ActivityListProps = {
    lastSyncAt: string | null;
    stored: number;
    splitsDone: number;
  };
  ```
  After, query key `activitiesKey(lastSyncAt)`:
  ```ts
  type ActivityListProps = {
    lastSyncAt: string | null;
  };
  ```

- [ ] **Step 1: Write failing tests** in `DataPage.test.tsx`: no "Last sync" and no "Not available from Garmin" text; a date input labelled "Fetch history from" plus a "Fetch history" button post `{"from":"2026-01-01","resume":false}`; a "Resume fetch history" button posts `{"from":"","resume":true}`; a 409 shows the server's message in a `role="alert"`; "Refresh" still posts `{"trigger":"refresh"}`.
- [ ] **Step 2: Run** `make test-web` → FAIL. **Step 3: Implement**; delete what becomes unused (`StatusPanel.tsx`, its helpers in `format.ts`). **Step 4: Run** `make lint && make test-web` → PASS.
- [ ] **Step 5: Commit** `feat(web): fetch history controls; drop the status panel`.

### Task 9: Docs

**Files:**
- Modify: `README.md`, `CLAUDE.md` (layout: add `internal/syncer/`; mark `internal/garminsync/` as unwired, kept for comparison), `docs/architecture-map.md` (package, tables, routes), `docs/decision-log.md`

- [ ] **Step 1:** README: first run = pick a fetch history date on the data page; the sync does nothing before that.
- [ ] **Step 2:** `make lint && make test` → PASS.
- [ ] **Step 3: Commit** `docs: syncer package`.

---

### Task 10: Kept fetch history requests

Owner decisions: "Kept fetch history requests" in the design (2026-12-18).

**Files:**
- Modify: `internal/db/migrations/00012_sync_log.sql`, `internal/db/migration_internal_test.go`, `internal/syncer/history_queries.go`, `internal/syncer/history.go`, `internal/syncer/history_internal_test.go`, `docs/architecture-map.md`

- `fetch_history` in migration 12 becomes (changed from: `item_type TEXT PRIMARY KEY`, no id, no `ended_at`):
  ```sql
  CREATE TABLE fetch_history (
      fetch_history_id BIGINT NOT NULL,   -- request time, ms since 1970; new
      item_type        TEXT NOT NULL,
      from_day         TEXT NOT NULL,
      to_day           TEXT NOT NULL,
      checkpoint       TEXT NOT NULL,
      ended_at         TEXT,              -- NULL while unfinished; new
      PRIMARY KEY (fetch_history_id, item_type)
  );
  ```
- `historyRow` (changed: `id` and `ended` added):
  ```go
  type historyRow struct {
      id         int64     // fetch_history_id; new
      itemType   string
      from       time.Time
      to         time.Time
      checkpoint time.Time
      ended      bool      // ended_at is set; new
  }
  ```
- Query signatures:
  ```go
  // startFetchHistory adds one row per itemTypes entry with fetch_history_id = at.UnixMilli(); deletes nothing. Changed: takes at.
  func startFetchHistory(ctx context.Context, database *db.DB, at, from, to time.Time) error
  // getHistory returns the rows of the newest request (highest fetch_history_id), in itemTypes order; none when the table is empty. Unchanged signature.
  func getHistory(ctx context.Context, database *db.DB) ([]historyRow, error)
  // setCheckpoint updates one row of request id. Changed: takes id.
  func setCheckpoint(ctx context.Context, database *db.DB, id int64, itemType string, checkpoint time.Time) error
  // finishFetchHistory adds the catch-up row and sets ended_at = endAt on request id's rows, in one transaction; deletes nothing. Changed: takes id and endAt.
  func finishFetchHistory(ctx context.Context, database *db.DB, id int64, endAt, to time.Time, location *time.Location) error
  ```
- `FetchHistory(_, resume = true)`: `errNothingToResume` when `getHistory` returns no rows or its rows have ended. `walkHistory` does nothing (no `sync_log` row) when the newest request has ended or there is none.

- [ ] **Step 1: Write failing tests:** `TestMigrationSyncLog` inserts two requests for `sleep` and checks `ended_at` defaults to NULL, and that a duplicate (`fetch_history_id`, `item_type`) fails; `TestFetchHistoryKeepsRequests` (a finished fetch history leaves 5 rows with `ended_at` set; a second fetch history adds 5 more rows with a higher id, the first five unchanged); `TestResumeReadsNewestRequest` (stop a fetch from 2026-10-15, start one from 2026-12-01 and stop it, resume → only December is asked; the October request's checkpoints unchanged); `TestResumeAfterFinishedRequest` → `errNothingToResume`; existing history tests updated for the kept rows.
- [ ] **Step 2: Run** `go test ./internal/db ./internal/syncer` → FAIL. **Step 3: Implement.** **Step 4: Run** `make lint && make test-go` → PASS.
- [ ] **Step 5: Commit** `feat(syncer): keep fetch history requests`.

---

## Claude's calls in this plan (not discussed; check these)

1. **Throttle ends the sync** and marks all its failed rows retry (as the stop button does), then the worker starts a new sync after 5 minutes. Today's worker waits inside the same sync.
2. **Throttle, 401 and 403 during the splits loop return at once**; only other errors let the loop go on.
3. ~~Unfinished fetch history comes first~~: rejected by the owner (2026-12-18). The sync reads only the sync rows and doesn't know about fetch history.
4. **Finishing a fetch history deletes its rows** in the same transaction as the catch-up row.
5. **`sync_log` count columns** (`from_day`, `to_day`, `activities`, `health_days`, `splits`) are left at their defaults; the new code doesn't fill them.
6. **Data page:** the status now comes from `/api/data/sync-status` (the page's `/api/data/status` call has no route on this branch since the activities refactor), and the activity list refreshes when `lastSyncAt` changes, no longer on stored counts.
7. **New read `health.HasDay`** in `internal/health`, for "today's HRV has arrived".
8. **A "Resume fetch history" button** on the data page, until the setup page exists.
9. **Trigger names** `throttle_retry` and `fetch_history` for runs the server starts itself.
10. **Error detail JSON** for sync errors becomes `{"item_type", "activity_id", "requests_so_far"}`; error code `permissions_error` for a 403; an interrupted sync gets an `errors` row with code `interrupted`.
11. **A fetch history run gets its own `sync_log` row** (`catchup = false`) while it runs, so its errors have a `link_id` and stop/restart work as for a sync.

## Execution

The owner picks how to build it after reading this plan: subagent-driven, inline, or a Ralph loop. Every "Claude's call" above should be settled first if a loop runs it, since a loop can't stop to ask.
