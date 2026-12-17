# Activities package: open questions

Goal (owner, 2026-12-17): move all activity code out of `internal/garminsync` into a new package `internal/activities`, which `garminsync` imports. `activities` cannot import `garminsync` (Go forbids import cycles).

## Decided

1. **Splits belong to activities** (owner, 2026-12-17). The `splits` table, its queries, `Split`, `RunsNeedingSplits`, `MarkNoSplits`, `SplitCounts` and the split-reset on a changed or deleted activity all go to `activities`.

## Open

Answer each under its heading. Nothing below is decided.

### 2. Clearing failed split fetches

Today a changed or deleted activity also deletes its row in `sync_failures` (the sync's table of failed Garmin requests), found by the key `SplitsItem(id)` = `"splits:<id>"`. `sync_failures` and its key format belong to the sync, which stays in `garminsync`. `RunsNeedingSplits` also reads `sync_failures` to skip runs whose splits failed too often.

Where does the code that touches `sync_failures` for splits live, and who owns the `"splits:"` key?

### 3. Fetching splits from Garmin

The sync's splits phase (`syncRun.splits`, `runSplits` in `splits.go`) calls Garmin (`Series`), turns the result into `Split` rows (`toSplits`) and records failures. Does this phase stay in `garminsync` (calling `activities` to store), or move to `activities`?

### 4. Fetching activities from Garmin

Same question for the activities phase: `syncRun.activityChunk` (in `sync.go`) lists activities from Garmin, converts them (`toActivity`, `localStart`) and stores them. `toActivity` takes a `garminconnect.Activity`. Which parts go to `activities`?

### 5. The activity tools

`list_activities` and `get_activity` are built on `dataTools`, a struct shared with the health tools, and use the `record`, `cleaner` and field helpers in `record_tools.go`, which the health tools also use. Do the activity tools move to `activities`? If so, where do the shared helpers go?

### 6. Tool registration

Today `garminsync` registers all its tools in one `init` (`tools.go`). If `activities` has tools, does it register them itself (like `search`, which `main.go` blank-imports), or does `garminsync` register them?

### 7. The Data page routes

`/api/data` routes in `garminsync` show activity counts, the latest activities, one activity's splits and split progress. Do these routes stay in `garminsync` (calling `activities`), or move?

### 8. Other packages

`chats` calls `garminsync.ActivityTypes` (for the `list_activities` description) and its tests use `garminsync.Activity` and `UpsertActivity`. These would point at `activities` instead. Any objection?

### 9. Tests

The garminsync test helpers (`helpers_test.go`, about 1,500 lines with the fake Garmin) serve both sync tests and activity tests. Activity tests moving to `activities` need some of them (opening a store, `mustUpsert`, `run(...)`). Duplicate what they need, or something else?
