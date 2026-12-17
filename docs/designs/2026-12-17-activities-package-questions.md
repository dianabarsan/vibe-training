# Activities and health packages: open questions

Goal (owner, 2026-12-17): move all activity code out of `internal/garminsync` into a new package `internal/activities`, and all health code into `internal/health`, both imported by `garminsync`. Neither can import `garminsync` (Go forbids import cycles).

## Decided

0. **Each package does one thing** (owner, 2026-12-17). `garminsync` only syncs between Garmin and the app, nothing else. Anything that reads or serves activities goes through `activities` (and health through `health`).
1. **Splits belong to activities** (owner, 2026-12-17). The `splits` table, its queries, `Split`, `RunsNeedingSplits`, `MarkNoSplits`, `SplitCounts` and the split-reset on a changed or deleted activity all go to `activities`.
2. **Health gets its own package too** (owner, 2026-12-17), called `health` (`internal/health`).
3. **The sync owns `sync_failures`** (owner, 2026-12-17), the table of failed Garmin requests.
4. **Fetching splits from Garmin moves to `activities`** (owner, 2026-12-17).
5. **`activities` registers its own tools** (owner, 2026-12-17). `garminsync` registers only a sync tool, if one exists; today none does, so `garminsync` would register no tools.
6. **`health` registers its own tools too** (owner, 2026-12-17).
8. **Tool helpers** (owner, 2026-12-17): the tool spec lives in `llmtools` (`ToolSpec`, `FromSpecs`, done in `8a0a176`). Each package that registers tools keeps its own small struct (database, location, …) for its tool methods, because Go allows methods only on a package's own types.
7. **Fetching activities from Garmin moves to `activities`** (owner, 2026-12-17): `activityChunk`'s work, `toActivity`, `localStart`.

## Open

Answer each under its heading. Nothing below is decided.

### 6. The activity tools

`list_activities` and `get_activity` are built on `dataTools`, a struct shared with the health tools, and use the `record`, `cleaner` and field helpers in `record_tools.go`, which the health tools also use. With health in its own package too, both tool sets leave `garminsync`. `ToolSpec` and the tools struct are decided (decision 8). Where do the shared record helpers (`record`, `field`, `pickInto`, `numeric`, `cleaner` in `record_tools.go`) go?

### 8. The Data page routes

`/api/data` routes in `garminsync` show activity counts, the latest activities, one activity's splits and split progress. Do these routes stay in `garminsync` (calling `activities`), or move?

### 9. Other packages

`chats` calls `garminsync.ActivityTypes` (for the `list_activities` description) and its tests use `garminsync.Activity` and `UpsertActivity`. These would point at `activities` instead. Any objection?

### 11. Tests

The garminsync test helpers (`helpers_test.go`, about 1,500 lines with the fake Garmin) serve both sync tests and activity tests. Activity tests moving to `activities` need some of them (opening a store, `mustUpsert`, `run(...)`). Duplicate what they need, or something else?

### 12. Refused health kinds

Garmin can refuse a health kind (for example HRV) for some days. Today `health_queries.go` stores this (`RefusedKinds`, `SetRefusedFrom`, `RefuseFrom`, `ClearRefused`), and the sync retries it later (`retry_refused.go`: `catchUpRefused`, `refuse`). Is this health data (move it) or sync bookkeeping (stays in `garminsync`)?

### 13. Fetching health from Garmin

The health phase (`healthChunk`, `fetchHealth`, `vo2MaxDate`, `healthDays` in `health.go`) calls Garmin and stores days. Same as questions 4 and 5: stays in the sync, or moves to `health`? `healthKinds` and the `Kind*` names are used by both the sync and the tools.

### 14. Split failures across the two packages

Decisions 3 and 4 meet here. Fetching splits (now in `activities`) records failed requests in `sync_failures` (owned by the sync). `RunsNeedingSplits` (in `activities`) reads `sync_failures` to skip runs whose splits failed too often. `UpsertActivity` and `DeleteActivitiesNotIn` (in `activities`) delete a run's `"splits:<id>"` rows from `sync_failures`. `activities` cannot import `garminsync`. How should `activities` record, read and clear split failures?
