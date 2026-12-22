# Activities and health packages: decisions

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
9. **Record helpers live in `llmtools`** (owner, 2026-12-17): `Record`, `Field`, `PickInto`, the `As*` conversions, `Cleaner`, `IsPrivate`, `SnakeCase`, for any tool to use.
10. **Split failures across the packages** (owner, 2026-12-17). The sync calls `activities` to fetch a run's splits; on error the sync records the failure in `sync_failures`. `RunsNeedingSplits` in `activities` does not read `sync_failures`; the sync filters the runs it returns, skipping those whose splits failed too often (owner, 2026-12-17, replacing an earlier "LEFT JOIN for now"). Clearing a changed or deleted run's split failures becomes two writes: `activities` reports the changed and deleted ids, then the sync clears their failures. Accepted risk: if the app stops between the two writes, a changed run keeps its old failure count, and one that had reached the limit never gets its new splits fetched.
11. **How the sync filters** (owner, 2026-12-17, "go with it, change later"): at the start of the splits phase the sync reads its given-up `"splits:"` items and adds those run ids to the set it already skips (`run.tried`), so the "tried + 1" limit counts them too.
12. **Activity routes move to `activities`** (owner, 2026-12-17): `GET /api/data/activities` and `GET /api/data/activities/{id}/splits`. `GET /api/data/status` is still open.
13. **`GET /api/data/status` splits into three calls** (owner, 2026-12-17): one for the sync's state, one for activities, one for health, each served by its own package. The UI is still to be decided; what the web app does today is not a constraint. Paths (owner, 2026-12-17): sync `GET /api/data/sync-status`, health `GET /api/data/health-count`, activities `GET /api/data/activity-count`; `GET /api/data/activities` stays the latest-activities list. `activity-count` also carries the split counts (done and total runs split). Each call returns its own group of today's fields, with the same names (owner, 2026-12-17): `sync-status` → `state`, `lastSyncAt`, `retryAt`, `skippedItems`, `unavailable`, `historyFrom`; `activity-count` → `counts`, `splits` (`done`, `total`); `health-count` → `health`.
14. **The web app switches to the three calls later** (owner, 2026-12-17), not in this move. `GET /api/data/status` goes away now; the Data page and the chat page's sync line stay broken until the web app is updated, because the server refactoring has more steps and keeping the UI current through each one costs too much.
15. **`chats` points at `activities`** instead of `garminsync` (owner, 2026-12-17): `ActivityTypes`, and `Activity` / `UpsertActivity` in its tests.
16. **Test helpers are copied for now** (owner, 2026-12-17): `activities` tests get copies of the garminsync helpers they need.
17. **Everything about failures to sync stays in the sync** (owner, 2026-12-17), including the refused health kinds (`RefusedKinds`, `SetRefusedFrom`, `RefuseFrom`, `ClearRefused`) and their retry (`retry_refused.go`).
19. **`garminsync` serves `GET /api/data/health-count` until `health` is designed** (owner, 2026-12-17).
18. **Fetching health from Garmin stays in the sync for now** (owner, 2026-12-17). The `health` package is designed after the activities move is done.
7. **Fetching activities from Garmin moves to `activities`** (owner, 2026-12-17): `activityChunk`'s work, `toActivity`, `localStart`.
