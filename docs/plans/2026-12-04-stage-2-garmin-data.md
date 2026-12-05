# Stage 2: Garmin Data In — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task, with the review loop in `docs/guidelines/review.md` after every task (a fresh `feature-dev:code-reviewer` each round, repeat until no findings, bring it to the user after 3 rounds; `/code-review high` on the whole stage at the end). Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Fetch 12 months of Garmin history once (activities, run splits, daily health), store it permanently in SQLite, keep it up to date with a background worker, and show it on a small Data page.

**Architecture:** A new `internal/store` package owns the SQLite database and its migrations. A new `internal/garminsync` package holds one background worker that talks to Garmin through a small interface (faked in tests), saves progress after every item, waits 5 minutes after throttling, and logs throttles and failures. `internal/server` gains `/api/data/*` routes; the React app gains a Data page that polls status.

**Tech Stack:** Go 1.27, `modernc.org/sqlite`, `github.com/pressly/goose/v3`, `github.com/dianabarsan/garmin-training/garmin-connect` v0.1.0, `testing/synctest`, React 19 + Vitest.

**Spec:** `docs/designs/2026-12-04-stage-2-garmin-data-design.md` (parent: `docs/designs/2026-12-04-training-app-design.md`).

## Global Constraints

- Follow `docs/guidelines/go.md` and `docs/guidelines/react.md`. Every task passes `make lint` and `make test` before review.
- Coverage ≥95% per `internal/` package (statements) and for `web/src/` (all four metrics). `cmd/` stays thin.
- New Go dependencies allowed (reason in each commit message): `github.com/dianabarsan/garmin-training/garmin-connect` v0.1.0, `modernc.org/sqlite`, `github.com/pressly/goose/v3`. Nothing else.
- Plain SQL only (no SQLite-only features beyond what Postgres also has, no ORM), so a later move to Postgres stays easy.
- Local ports: app 47813, Vite dev server 47814. Never 8080.
- Tests never call real Garmin. Goroutines/timers are tested in `testing/synctest`; no `time.Sleep`.
- The Garmin key and tokens never appear in logs, the database, API responses or the browser.
- New settings: `GARMIN_API_KEY` (optional; empty = "not connected"), `DATABASE_PATH` (default `data/vibe-training.db`), `TZ` (optional IANA name; default the server's local zone). `data/` is gitignored.
- Fly deploy stays out of scope. Local Docker must work with the database.

## Review Focus

1. **Program stopped mid-backfill** (Ctrl-C between items) → next start resumes from saved progress, nothing already stored is fetched again. Test in Task 3.
2. **Garmin throttles during a sync** → status shows throttled with the retry time, a sync-log row records time, phase and requests-so-far, and the worker resumes on its own after 5 minutes (synctest). Test in Task 3.
3. **An activity deleted in Garmin Connect within the sync window** → removed from the app with its splits on the next sync; one outside the window is kept. Test in Task 3.
4. **Treadmill run with no distance** (`ErrNoDistance`) → stored with no splits, not counted as failed, never retried. Test in Task 3.
5. **Data page left open during a long backfill** → progress updates by itself without reload, and polling stops when the page is left. Test in Task 5.

---

### Task 1: Settings for Garmin, database and time zone

**Files:**
- Modify: `internal/config/config.go`, `internal/config/config_test.go`, `cmd/vibe-training/main.go`, `.env.example`, `.gitignore`

**Interfaces:**
- Produces: `config.Config` gains `GarminAPIKey string`, `DatabasePath string`, `Location *time.Location`.

- [ ] **Step 1: Write the failing tests** in `internal/config/config_test.go`

```go
func TestLoadGarminKeyOptional(t *testing.T)   // unset → GarminAPIKey == "" and no error; set → value kept
func TestLoadDatabasePathDefault(t *testing.T) // unset → "data/vibe-training.db"; DATABASE_PATH=/x/y.db → kept
func TestLoadTimeZone(t *testing.T)            // TZ unset → Location == time.Local; TZ=Europe/Bucharest → Location.String()=="Europe/Bucharest"; TZ=Mars/Olympus → error containing "TZ"
```

- [ ] **Step 2: Run** `go test ./internal/config/` → FAIL (fields undefined).
- [ ] **Step 3: Implement.** Bad `TZ` joins the existing error list. `main.go` blank-imports `time/tzdata` so zones work in the distroless image. `.env.example` documents the three settings (key: "from https://connect.garmin.com/app/settings/personalApiToken; leave empty to run without Garmin"). `.gitignore` adds `data/`.
- [ ] **Step 4: Run** `make lint && make test` → PASS.
- [ ] **Step 5: Commit** `feat(config): Garmin key, database path and time zone settings`

---

### Task 2: SQLite store with migrations

**Files:**
- Create: `internal/store/store.go`, `internal/store/migrations/00001_garmin_data.sql`, `internal/store/activities.go`, `internal/store/health.go`, `internal/store/progress.go`, `internal/store/synclog.go`, `internal/store/*_test.go`

**Interfaces:**
- Produces (package `store`):
  - `Open(ctx context.Context, path string) (*Store, error)` — creates the parent folder (0o700), opens SQLite (`modernc.org/sqlite`, WAL, `busy_timeout`, foreign keys on), runs embedded goose migrations. An unwritable folder returns an error naming the path. `(*Store).Close() error`.
  - `type Activity struct { ID int64; StartLocal time.Time; Day string /*YYYY-MM-DD*/; TypeKey, Name string; DistanceM, DurationS, AvgHR float64; Raw json.RawMessage }`
  - `UpsertActivity(ctx, Activity) (changed bool, err error)` — `changed` is true when new, or when distance, duration or type differ from the stored row.
  - `DeleteActivitiesNotIn(ctx, fromDay, toDay string, keep []int64) (deleted int, err error)` — also deletes their splits.
  - `LatestActivities(ctx, limit int) ([]Activity, error)` (newest first, without `Raw`); `ActivityCounts(ctx) (map[string]int, error)` keyed by type; `EarliestDay(ctx) (string, error)`.
  - `type Split struct { Index int; DistanceM, DurationS, AvgHR float64; Partial bool }`; `ReplaceSplits(ctx, activityID int64, []Split) error`; `Splits(ctx, activityID int64) ([]Split, error)`; `MarkNoSplits(ctx, activityID int64) error`; `RunsNeedingSplits(ctx, limit int) ([]int64, error)` (runs with neither splits nor the no-splits mark nor a skipped failure); `SplitCounts(ctx) (done, total int, err error)`.
  - `UpsertHealthDay(ctx, kind, day string, raw json.RawMessage) error` with kinds `"daily"`, `"sleep"`, `"hrv"`, `"vo2max"`; `HealthDayCounts(ctx) (map[string]int, error)`.
  - Progress: `GetProgress(ctx) (Progress, error)`, `SetProgress(ctx, Progress) error` with `type Progress struct { BackfillFrom string; ActivitiesDoneTo, HealthDoneTo string /*YYYY-MM-DD, "" = not started*/; LastSyncAt time.Time }`.
  - Failures: `RecordFailure(ctx, item string, reason string) (attempts int, err error)`; `ClearFailure(ctx, item string) error`; `SkippedItems(ctx) (int, error)` (attempts ≥ 3); `ResetSkipped(ctx) error` (lets Refresh retry them once more).
  - Sync log: `LogEvent(ctx, Event) error`; `Events(ctx, limit int) ([]Event, error)` with `type Event struct { At time.Time; Kind /*"throttled"|"failed"*/, Phase, Item string; Attempt, RequestsSoFar int; Reason string }`.

- [ ] **Step 1: Write the failing tests** (each opens a fresh store in `t.TempDir()`):

```go
func TestOpenCreatesFolderAndMigrates(t *testing.T)     // path in a new subfolder → file exists; reopening is a no-op (migrations idempotent)
func TestOpenUnwritableFolder(t *testing.T)             // folder chmod 0o500 → error containing the path
func TestUpsertActivityReportsChanges(t *testing.T)     // new → true; same → false; distance changed → true; type changed → true
func TestDeleteActivitiesNotIn(t *testing.T)            // 3 in window, keep 2 → 1 deleted with its splits; activity outside window untouched
func TestSplitsRoundTripAndRunsNeedingSplits(t *testing.T) // run without splits listed; after ReplaceSplits or MarkNoSplits not listed; non-run never listed
func TestFailuresSkipAfterThree(t *testing.T)           // attempts 1,2,3; SkippedItems==1 after 3; ResetSkipped → 0; ClearFailure removes
func TestHealthDaysUpsertAndCount(t *testing.T)
func TestProgressRoundTrip(t *testing.T)
func TestEventsNewestFirst(t *testing.T)
```

- [ ] **Step 2: Run** `go test ./internal/store/` → FAIL.
- [ ] **Step 3: Implement.** Migrations embedded with `//go:embed migrations/*.sql`, run with `goose.NewProvider(goose.DialectSQLite3, db, fsys)`. Keep raw Garmin JSON in `activities.raw` and `health_days.raw`. Primary keys: activities `id`; health_days `(kind, day)`; splits `(activity_id, idx)`. Use only standard SQL types and `INSERT ... ON CONFLICT ... DO UPDATE` (supported by both SQLite and Postgres). Running type = `TypeKey` equal to `running` or containing `running` (trail_running, treadmill_running, track_running) — one helper `IsRun(typeKey string) bool` exported for Task 3.
- [ ] **Step 4: Run** `make lint && make test` → PASS, `internal/store` ≥95%.
- [ ] **Step 5: Commit** `feat(store): SQLite store for Garmin data with migrations`

---

### Task 3: Background sync worker

**Files:**
- Create: `internal/garminsync/garmin.go` (interface + adapter over the library), `internal/garminsync/worker.go`, `internal/garminsync/window.go`, `internal/garminsync/*_test.go` (with a fake `Garmin`)

**Interfaces:**
- Consumes: `store.*` from Task 2; `config.Config` from Task 1.
- Produces (package `garminsync`):
  - `type Garmin interface { Activities(ctx, from, to time.Time) ([]garminconnect.Activity, error); Series(ctx, id int64) (garminconnect.ActivitySeries, error); Dailies(ctx, from, to time.Time) ([]garminconnect.DailySummary, error); Sleep(ctx, from, to time.Time) ([]garminconnect.Sleep, error); HRV(ctx, from, to time.Time) ([]garminconnect.HRVSummary, error); VO2Max(ctx, from, to time.Time) ([]garminconnect.VO2MaxDay, error) }` — every method is one Garmin request (Activities may page; count each page).
  - `NewGarmin(apiKey string, counter *RequestCounter) Garmin` — real adapter: `garminconnect.New(WithTokenSource(auth...), WithHTTPClient(&http.Client{Transport: counter}))`; `Activities` uses `AllActivities` with `IncludeChildren: true`.
  - `type RequestCounter` — an `http.RoundTripper` wrapper counting requests per sync run (`Reset()`, `Count() int`).
  - `New(st *store.Store, g Garmin, counter *RequestCounter, loc *time.Location, log *slog.Logger, now func() time.Time) *Worker`; `g == nil` means not connected.
  - `(*Worker) Run(ctx context.Context)` — blocks until ctx ends; does a sync at start, then waits for triggers.
  - `(*Worker) Trigger()` — non-blocking; extra triggers while busy or waiting are dropped. `(*Worker) TriggerIfStale()` — triggers only if the last sync ended ≥15 minutes ago.
  - `(*Worker) FetchAnotherYear()` — moves `BackfillFrom` 12 months earlier and triggers.
  - `(*Worker) Status() Status` with `type Status struct { State string /*"not_connected"|"key_rejected"|"syncing"|"throttled"|"up_to_date"|"idle"*/; RetryAt time.Time; LastSyncAt time.Time; SkippedItems int; Unavailable []string }`.
  - Constants: `throttleWait = 5 * time.Minute`, `staleAfter = 15 * time.Minute`, `maxAttempts = 3`, `minWindowDays = 2`, `backfillMonths = 12`, `chunkDays = 29` (requests stay ≤31 days, the library's sleep range cap).

**Behaviour (from the spec):**
- Backfill order: activities from `BackfillFrom` to today in `chunkDays` chunks (save `ActivitiesDoneTo` after each chunk) → health kinds in chunks (save `HealthDoneTo`) → splits for `RunsNeedingSplits` one run at a time. Each window adds one extra day at each end. "Today" uses `loc`.
- Sync window after the backfill: from `max(minWindowDays, days since LastSyncAt)` ago to today; re-fetch activities and health in it; `DeleteActivitiesNotIn` for the window; re-fetch splits only when `UpsertActivity` reported a change; a run that stops being a run loses its splits.
- Splits: `series.Splits(1000)` → `ReplaceSplits`; `ErrNoDistance` → `MarkNoSplits` (not a failure).
- Errors: `auth.ErrInvalidKey` → state `key_rejected`, stop until restart. `ErrRateLimited` → log a warning and `LogEvent{Kind:"throttled", Phase, RequestsSoFar: counter.Count()}`, state `throttled` with `RetryAt = now+throttleWait`, wait (cancellable by ctx), then resume. `ErrForbidden` on a health kind → add the kind to `Unavailable`, skip that kind. Any other per-item error → `RecordFailure`, log a warning and `LogEvent{Kind:"failed", Item, Attempt, Reason}`; at `maxAttempts` the item is skipped. Refresh calls `ResetSkipped` first.
- Never log the key; error reasons are the library error strings (the library doesn't include the key).

- [ ] **Step 1: Write the failing tests** with a fake `Garmin` (scripted responses and errors per call) and a real store in `t.TempDir()`; run worker tests inside `synctest.Test`:

```go
func TestBackfillStoresTwelveMonths(t *testing.T)        // fake has activities/health across 13 months → only the last 12 (+1 day) stored; status up_to_date
func TestBackfillResumesAfterStop(t *testing.T)          // cancel ctx after chunk 2 → restart → chunk 1-2 not requested again; final data complete
func TestSplitsComputedForRuns(t *testing.T)             // run gets splits from Series().Splits(1000); strength gets none
func TestTreadmillRunWithoutDistance(t *testing.T)       // ErrNoDistance → no splits, no failure, not retried on next sync
func TestThrottleWaitsFiveMinutesThenResumes(t *testing.T) // ErrRateLimited once → status throttled, RetryAt = now+5m, event logged with RequestsSoFar; after synctest advances 5m → resumes and finishes
func TestShutdownDuringThrottleWait(t *testing.T)        // cancel ctx while waiting → Run returns promptly
func TestFailedItemSkippedAfterThreeAttempts(t *testing.T) // Series fails with ErrServer on 3 syncs → 3 failed events, SkippedItems==1, backfill still completes; Trigger after ResetSkipped retries it
func TestKeyRejectedStops(t *testing.T)                  // auth.ErrInvalidKey → status key_rejected, no further calls
func TestForbiddenHealthKindMarkedUnavailable(t *testing.T) // ErrForbidden on HRV → Unavailable == ["hrv"], other kinds still stored
func TestSyncWindowMinimumTwoDays(t *testing.T)          // last sync 1h ago → window covers 2 days (+1 each end)
func TestSyncWindowCoversGap(t *testing.T)               // last sync 9 days ago → window covers 9 days (+1 each end)
func TestDeletedInGarminRemovedWithinWindow(t *testing.T) // activity missing from window response → deleted with splits; older one kept
func TestChangedRunGetsNewSplits(t *testing.T)           // distance changed → Series requested again; unchanged → not
func TestTriggerWhileBusyIsDropped(t *testing.T)         // two Triggers during a sync → exactly one extra sync
func TestTriggerIfStale(t *testing.T)                    // within 15 min → no sync; after → sync
func TestFetchAnotherYear(t *testing.T)                  // BackfillFrom moves back 12 months; older activities fetched
func TestNotConnected(t *testing.T)                      // g == nil → status not_connected, Run just waits for ctx
func TestRequestCounterCountsRoundTrips(t *testing.T)    // httptest server, 3 requests → Count()==3, Reset → 0
```

- [ ] **Step 2: Run** `go test ./internal/garminsync/` → FAIL.
- [ ] **Step 3: Implement** per Interfaces and Behaviour. The adapter (`NewGarmin`) is thin; cover it with one test against an `httptest` server using `garminconnect.WithBaseURL` if the library allows a non-HTTPS base URL in tests, otherwise keep it under 15 lines and note it in the report.
- [ ] **Step 4: Run** `make lint && make test` → PASS, `internal/garminsync` ≥95%.
- [ ] **Step 5: Commit** `feat(garminsync): background worker for backfill and sync`

---

### Task 4: Data API and wiring

**Files:**
- Create: `internal/server/data.go`, `internal/server/data_test.go`
- Modify: `internal/server/server.go`, `cmd/vibe-training/main.go`

**Interfaces:**
- Consumes: `store.Store`, `garminsync.Worker` (`Status`, `Trigger`, `TriggerIfStale`, `FetchAnotherYear`).
- Produces: `server.New(cfg config.Config, files fs.FS, data DataSource) http.Handler` where `type DataSource interface { Status() garminsync.Status; Trigger(); TriggerIfStale(); FetchAnotherYear(); Summary(ctx) (DataSummary, error); Latest(ctx, limit int) ([]store.Activity, error); Splits(ctx, id int64) ([]store.Split, error) }` (a small adapter in `main.go` or `server` joins worker + store). All routes behind `requireLogin`:
  - `GET /api/data/status` → `{"state","retryAt","lastSyncAt","skippedItems","unavailable","counts":{type:n},"health":{kind:n},"splits":{"done","total"},"historyFrom"}`; also calls `TriggerIfStale()`.
  - `GET /api/data/activities` → latest 20: `[{"id","day","type","name","distanceM","durationS"}]`.
  - `GET /api/data/activities/{id}/splits` → `[{"index","distanceM","durationS","avgHR","partial"}]`; non-numeric id → 400.
  - `POST /api/data/refresh` → 202, calls `Trigger()` (after `ResetSkipped`).
  - `POST /api/data/fetch-year` → 202, calls `FetchAnotherYear()`.
- `main.go`: open the store (startup error names `DATABASE_PATH`), build the worker (`nil` Garmin when no key), run it in a goroutine with the server's context, close the store after the server and worker stop.

- [ ] **Step 1: Write the failing tests** with a fake `DataSource`: each route's status code and JSON shape; logged out → 401; `GET /status` calls `TriggerIfStale` once; refresh/fetch-year call the right method; bad id → 400; status JSON never contains the key (fake config has a key; assert absent from all bodies).
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4:** `make lint && make test` → PASS.
- [ ] **Step 5: Commit** `feat(server): data API and worker wiring`

---

### Task 5: Data page

**Files:**
- Create: `web/src/api/data.ts`, `web/src/api/data.test.ts`, `web/src/features/data/DataPage.tsx`, `web/src/features/data/DataPage.test.tsx`, `web/src/features/data/ActivityRow.tsx`
- Modify: `web/src/features/home/Home.tsx` (link/button to the Data page), `web/src/App.tsx` or `Session.tsx` (simple view switch: home ↔ data; no router library)

**Interfaces:**
- Consumes: the JSON from Task 4.
- Produces: `data.ts` exports `getStatus()`, `getActivities()`, `getSplits(id)`, `refresh()`, `fetchYear()`, typed to Task 4's shapes; HTTP errors throw.

**Behaviour:** status line text per state — `not_connected`: "Garmin: not connected (add GARMIN_API_KEY)"; `key_rejected`: "Garmin rejected the key"; `syncing`: "Syncing…"; `throttled`: "Throttled by Garmin, retrying at HH:MM" (local time); `up_to_date`: "Up to date"; plus "last sync N min ago", "N items couldn't be fetched" when >0, and "Not available from Garmin: …" when any. Backfill bar: `<progress value={done} max={total}>` with "done / total runs split". Counts per type and per health kind, "History from: YYYY-MM-DD", buttons Refresh and Fetch another year (disabled while syncing/throttled). Latest 20 activities; a run row is a button that expands its "Computed splits" table. Polls status every 5 s with `setInterval` in an effect that clears on unmount; refetches activities when `lastSyncAt` changes.

- [ ] **Step 1: Write the failing tests** (fake timers via `vi.useFakeTimers`, mocked `api/data`): each state's text; throttled shows the retry time; progress bar values; skipped/unavailable lines appear only when relevant; Refresh/Fetch call the API and are disabled while syncing; expanding a run shows its splits table, a strength row isn't expandable; polling updates the status after 5 s without user action; unmount stops polling (no further calls); API error shows an alert.
- [ ] **Step 2: Run** `cd web && npm test` → FAIL. **Step 3: Implement** (mobile-first, labels/roles per react.md). **Step 4:** `make lint && make test` → PASS, web coverage ≥95% all metrics.
- [ ] **Step 5: Commit** `feat(web): Data page with live sync status`

---

### Task 6: Docker with a database, docs, real check

**Files:**
- Modify: `Dockerfile`, `README.md`, `CLAUDE.md`, `.env.example` (if not complete)

- [ ] **Step 1: Dockerfile:** create `/data` owned by the non-root user (copy an empty dir with `--chown=nonroot:nonroot` from the build stage), `ENV DATABASE_PATH=/data/vibe-training.db`.
- [ ] **Step 2: README:** Garmin key (where to create it, `GARMIN_API_KEY` in `.env`, unquoted), `DATABASE_PATH`, `TZ`; "Run with Docker" adds `-v "$PWD/data:/data"` and `-p 47813:47813`; the Data page (what it shows; first backfill takes a while; computed splits differ slightly from Garmin Connect's device laps); the sync log (where it is: server log and the `sync_log` table, e.g. `sqlite3 data/vibe-training.db 'select * from sync_log order by at desc limit 20'`); the Fly section says to wait for the deploy stage (no volume yet). Run web's Prettier on the README.
- [ ] **Step 3: CLAUDE.md:** project layout adds `internal/store/` and `internal/garminsync/`.
- [ ] **Step 4: Check:** `make lint && make test`; `docker build -t vibe-training .`; run it with a fake key and `-v` to a temp folder on port 47813 → `/healthz` ok, database file created in the mounted folder, Data page status `key_rejected` or `syncing` (no real key used here). Remove container and image.
- [ ] **Step 5: Commit** `feat: local Docker with database; stage 2 docs`
- [ ] **Step 6: Real check (controller, with the user):** the user adds their real `GARMIN_API_KEY` to `.env`; run `make run`, watch the backfill on the Data page, compare a few activities with Garmin Connect (date, type, distance, duration exact), check the sync log. Not done by a subagent.
