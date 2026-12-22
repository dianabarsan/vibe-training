# Health Package Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans (the owner chose native execution) to implement this plan task-by-task. Stop after each task to show the owner. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Move health data code (types, Garmin fetch, storing, tools, the health-count route) out of `internal/garminsync` into a new `internal/health` package that `garminsync` imports, so `garminsync` only syncs.

**Architecture:** Same split as activities. First, inside `garminsync`: the refused-type functions get their own file, and the Garmin fetch is separated from the sync run. Then the data layer moves to `health`, then the tools, then the route.

**Tech Stack:** Go, SQLite (`internal/db`), `garmin-connect` library, `llmtools` registry.

**Spec:** `docs/designs/2026-12-17-health-package-questions.md` (decided 1–4), with `docs/designs/2026-12-17-activities-package-questions.md` decisions 0, 2, 6, 8, 16, 17. Health decision 1 replaces activities decisions 18 (fetching health stays in the sync) and 19 (garminsync serves health-count).

## Global Constraints

- `garminsync` only syncs. Anything that reads or serves health data goes through `health`.
- `health` never imports `garminsync` (import cycle).
- These move to `health` (health decision 1):
  - the health type names and the type list;
  - the Garmin fetch and the day storing (`health_days`);
  - the four tools (`get_sleep`, `get_daily`, `get_hrv`, `get_vo2max`);
  - `GET /api/data/health-count` → `{health}`, same JSON as today.
- These stay in `garminsync` (health decision 1, activities decision 17):
  - `healthChunk`;
  - the `ErrForbidden` check;
  - `sync_failures`;
  - all refused-type code, in `refused_health_types_queries.go` (health decision 2).
- The sync reads the type list from `health` (health decision 3).
- Test helpers needed by `health` tests are copied (health decision 4).
- Each package that registers tools keeps its own small tools struct (activities decision 8).
- The web app is not changed. The health-count JSON stays the same.
- Project rules:
  - subject-first file names; functions without SQL are not in `*_queries.go`;
  - test files match the file they test; one `helpers_test.go` (and `helpers_internal_test.go`) per package, with no tests in them;
  - `TestTool<Name>Definition` per tool in the owning package;
  - no one- or two-letter names; `type` names that Go forbids become `<thing>Type`;
  - 95% coverage per package; `make lint` 0 issues;
  - one commit per task; log every own call in `docs/decision-log.md`.

## Calls made in this plan (not owner decisions; logged when executed)

- **Exported names drop the package name:**
  - `health.TypeDaily`, `TypeSleep`, `TypeHRV`, `TypeVO2Max`
  - `health.Types` (the list, was `healthTypes`)
  - `health.Day` (was `HealthDay`)
  - `health.FetchDays`
  - `health.UpsertDay` (was `UpsertHealthDay`)
  - `health.Days` (was `HealthDays`)
  - `health.Counts` (was `HealthDayCounts`)
- **One day type.** `FetchDays` returns `[]Day`, the same type `Days` reads back. The private `healthDay` goes.
- **No store-many function.** The sync loops `health.UpsertDay` per day as today, so writes and the `savedDays` count are unchanged.
- **The private copies go.** `typeSleep`, `typeDaily`, `typeHRV` and `typeVO2Max` in the tool code are dropped for the exported constants.
- **Files in `health`:**
  - `health.go`: types, list, `Day`, `FetchDays`;
  - `health_queries.go`;
  - `tools.go`: `init`, specs, the `healthTools` struct;
  - `health_tools.go`: tool code;
  - `feature.go`;
  - `routes.go`.
- **`garminsync` keeps `health.go`**, holding only `healthChunk`.
- **`health.Start`** follows the feature signature but has no `Shutdown` (no background work).

## Review Focus

1. A Garmin error while fetching health (403, throttle, rejected key) still reaches the sync's handling: 403 marks the type unavailable, and the others go through `syncRun.failed`. Pinned in Task 1.
2. A type refused before the move is still skipped and retried by the sync after it. Pinned by the existing retry tests, which run unchanged in Tasks 1–2.
3. The model still gets all four health tools, with the same names, descriptions and parameters. Pinned in Task 3 (definition tests move with the tools; the cmd tool list test).
4. `GET /api/data/health-count` answers the same JSON behind the login check after the move. Pinned in Task 4 (route test and the cmd route list).
5. An unknown health type is still refused when storing. Pinned in Task 2 (`TestUpsertDayRejectsUnknownType`).

---

### Task 1: Refused-type file and the fetch split (inside `garminsync`)

**Files:**
- Create: `internal/garminsync/refused_health_types_queries.go`, `internal/garminsync/refused_health_types_queries_test.go`
- Modify: `internal/garminsync/health_queries.go`, `health_queries_test.go`, `health.go`, `health_test.go`

**Interfaces:**
- Produces: `FetchDays(ctx context.Context, garmin garminconnector.Garmin, healthType string, from, to time.Time) ([]HealthDay, error)` in `health.go`. It returns Garmin's error unchanged and skips entries without a date.

- [ ] **Step 1: Move** `RefusedHealthTypes`, `SetRefusedFrom`, `RefuseFrom` and `ClearRefused` to `refused_health_types_queries.go`. Move their tests, and their entries in the database-error test, to `refused_health_types_queries_test.go` (`TestRefusedHealthTypesQueriesReturnDatabaseErrors`).
- [ ] **Step 2: Write failing tests** in `health_test.go`:
  - `TestFetchDaysSkipsEntriesWithoutDate`: a fake with days `2026-12-01` and `""` for sleep gives one `HealthDay` with `Day == "2026-12-01"`.
  - `TestFetchDaysReturnsGarminError`: a fake returning `garminconnect.ErrForbidden`. `errors.Is(err, garminconnect.ErrForbidden)` is true and the list is nil.
- [ ] **Step 3: Run** `go test ./internal/garminsync/ -run FetchDays`. Expected: FAIL, `FetchDays` undefined.
- [ ] **Step 4: Implement.** `FetchDays` replaces `syncRun.fetchHealth` and returns `[]HealthDay`; the private `healthDay` goes. `healthChunk` calls `FetchDays(ctx, run.garmin, …)`, with its error handling unchanged.
- [ ] **Step 5: Run** `make test-go` and `make lint`. Expected: all pass, 0 issues.
- [ ] **Step 6: Commit** `refactor: refused health types file; health fetch apart from the sync run`.

### Task 2: The `health` package (data layer)

**Files:**
- Create: `internal/health/health.go`, `health_queries.go`, `health_test.go`, `health_queries_test.go`, `health_queries_internal_test.go`, `helpers_test.go`, `helpers_internal_test.go`
- Modify: `internal/garminsync/` (every user of the moved names), `CLAUDE.md`, `docs/architecture-map.md`, `docs/guidelines/go.md` (the package list)

**Interfaces:**
- Consumes: `FetchDays` from Task 1.
- Produces:
  - `health.TypeDaily`, `TypeSleep`, `TypeHRV`, `TypeVO2Max`
  - `health.Types []string`, in fetch order: daily, sleep, hrv, vo2max
  - `type Day struct{ Day string; Raw json.RawMessage }`
  - `FetchDays(ctx, garmin garminconnector.Garmin, healthType string, from, to time.Time) ([]Day, error)`
  - `UpsertDay(ctx, database *db.DB, healthType, day string, raw json.RawMessage) error`
  - `Days(ctx, database, healthType, fromDay, toDay string) ([]Day, error)`
  - `Counts(ctx, database) (map[string]int, error)`

- [ ] **Step 1: Move the tests:**
  - `TestFetchDays*` and `TestVO2MaxDayFromAnyEstimate` to `health/health_test.go`;
  - `TestHealthDaysUpsertAndCount`, `TestUpsertHealthDayRejectsUnknownType` (renamed `TestUpsertDayRejectsUnknownType`) and `TestHealthDays` (renamed `TestDays`) to `health/health_queries_test.go`, using the new names;
  - the database-error entries for `UpsertDay`, `Days` and `Counts` to `TestHealthQueriesReturnDatabaseErrors` there;
  - `TestCorruptHealthRowsAreReported` to `health/health_queries_internal_test.go`.

  Copy only the helpers these tests need into `health/helpers_test.go`: a store, a fake Garmin with health methods, and `wantDatabaseErrors`. `TestForbiddenHealthTypeMarkedUnavailable` stays in `garminsync`.
- [ ] **Step 2: Run** `go test ./internal/health/`. Expected: FAIL, package has no non-test files.
- [ ] **Step 3: Move the code** to `health/health.go` and `health/health_queries.go`, with the Interfaces names. Update `garminsync` (`sync.go`, `worker.go`, `retry_refused.go`, `health.go`, the tool code, routes and tests) to use `health.*`. `garminsync/health.go` keeps only `healthChunk`.
- [ ] **Step 4: Run** `make test-go`, `make lint` and `go test -cover ./internal/health/ ./internal/garminsync/`. Expected: all pass, 0 issues, each package ≥ 95%.
- [ ] **Step 5: Update docs.** CLAUDE.md layout gets an `internal/health/` line, and the `garminsync` line loses the health tables. Add a `health` row and `health_days` to the architecture map. Add `health` to go.md's package list.
- [ ] **Step 6: Commit** `refactor: health package for health data`.

### Task 3: Health tools

**Files:**
- Create: `internal/health/tools.go`, `health_tools.go`, `tools_test.go`, `health_tools_test.go`, `export_test.go`
- Delete: `internal/garminsync/tools.go`, `health_tools.go`, `tools_test.go`, `health_tools_test.go`; `BuildTools` in `garminsync/export_test.go`
- Modify: `docs/architecture-map.md` (tools column)

**Interfaces:**
- Produces: `health` registers `get_sleep`, `get_daily`, `get_hrv` and `get_vo2max` in `init`, with the same specs, through a `healthTools{database, location}` struct. `garminsync` registers no tools.

- [ ] **Step 1: Move the tests** (`TestGetSleep*`, `TestGetDaily*`, `TestGetHRV`, `TestGetVO2Max`, `TestTool*Definition`, `TestToolMissingFieldsOmitted`, `TestToolBadRange`, `TestToolBadArguments`). Rename `TestInitRegistersGarminTools` to `TestInitRegistersHealthTools`. Copy the tool helpers they need.
- [ ] **Step 2: Run** `go test ./internal/health/`. Expected: FAIL, `BuildTools` undefined.
- [ ] **Step 3: Move the code.** Drop the private `type*` constants. `garminsync` loses its `init`.
- [ ] **Step 4: Run** `make test-go`, `make lint` and the coverage check. Expected: all pass. The cmd tool list test still lists the four health tools.
- [ ] **Step 5: Commit** `refactor: health registers its own tools`.

### Task 4: Health-count route

**Files:**
- Create: `internal/health/feature.go`, `routes.go`, `routes_test.go`
- Modify: `internal/garminsync/routes.go`, `routes_test.go`, `cmd/vibe-training/main.go` (`startFeatures`), `docs/architecture-map.md` (routes), `CLAUDE.md` (route mentions)

**Interfaces:**
- Produces:
  - `health.Start(env llmtools.Env, _ llmconnector.Model, _ garminconnector.Garmin) *Feature`;
  - `(*Feature).Routes()` → `{"GET /api/data/health-count": …}`, with body `{"health": {<type>: <days>}}` and `{}` when empty.

- [ ] **Step 1: Move the tests** `TestHealthCount` and `TestHealthCountError` (500, no database words). Add `TestHealthRoutes`: exactly one route.
- [ ] **Step 2: Run** `go test ./internal/health/`. Expected: FAIL, `Start` undefined.
- [ ] **Step 3: Implement.** `garminsync` drops `healthCount` and `healthCountJSON`, and `TestDataRoutes` expects 4 routes. `main.go` starts `health` after `activities` and adds it to `features`.
- [ ] **Step 4: Run** `make test`, `make lint` and the coverage check. Expected: all pass, and the cmd route list still has `GET /api/data/health-count`.
- [ ] **Step 5: Smoke run** on port 47813 with a scratch database: log in, then `GET /api/data/health-count` → 200 `{"health":{}}`.
- [ ] **Step 6: Commit** `refactor: health serves health-count`.
