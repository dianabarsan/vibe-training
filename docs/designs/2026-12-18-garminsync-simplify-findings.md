# garminsync: what looks complex

Date: 2026-12-18. Status: findings only. Nothing here is decided.

Goal (owner, 2026-12-18): a clear line between what each part does, and less of one job spread across many functions. The ideas are simple; they are tangled to the point of needing about 2,000 lines.

Read from the code at `f605f56`. The package has about 1,950 lines of production code in 13 files and about 4,500 lines of tests. Function map: `docs/garminsync-functions.md`.

From outside, only these are used: `garminsync.Start` (`cmd/vibe-training/main.go:100`), the `Status` type (`internal/chats`), and the `Feature` methods (`Shutdown`, `Status`, `Routes`).

## F1. Exported names nobody outside uses

`Worker`, `New`, `Worker.Run`, `Progress`, `GetProgress`, `SetProgress`, `RecordFailure`, `DeleteFailure`, `DeleteFailures`, `GetRetryableItems`, `GetGivenUpSplits`, `GetSkippedItemCount`, `MaxAttempts`, `SplitsItem`, `Sync`, `SyncEnd`, `StartSync`, `FinishSync`, `GetOpenSyncs`, `GetLastSync`, the refused-type queries, and the `Trigger*` and `State*` constants are exported. Only code inside the package and its tests call them.

## F2. Two layers: `Feature` and `Worker`

`Feature` holds a `Worker`, starts its goroutine and forwards `Status`. It also keeps `database` only so `syncStatus` can read `BackfillFrom`. `Worker` holds the real state. So the outside sees one type and the inside has two with a thin line between them.

## F3. The line between `Worker` and `syncRun` is blurred

- `syncRun` copies `database`, `garmin`, `location`, `log`, `now` from the worker and also keeps a `worker` pointer to call `setLastSyncAt`, `markUnavailable`, `markAvailable` and `recordError`.
- The end of a sync is split across `Worker.sync`, `Worker.finish`, `Worker.outcome`, `Worker.ranToEnd`, `syncRun.complete`, `syncRun.markSynced` and `syncRun.end`.
- `record.go` has methods on both types. `window.go` has `syncRun.setWindow`.

## F4. The same fact is kept in several places

| Fact | Where it lives |
|---|---|
| Last sync end | `Progress.LastSyncEnd` (DB) and `Worker.lastSyncAt` (memory) |
| Skipped item count | `sync_failures` (DB) and `Worker.skipped` (memory, refreshed after each sync) |
| Refused health types | `refused_health_types` (DB), `Worker.unavailable`, `syncRequest.refused`, `syncRun.refused`, and the `retryRefused` flag |
| Last sync id and outcome | read from the DB on every `Status` call |

So some status parts are read live from the DB and some are cached in memory.

## F5. A sync request is held in four pieces

The `trigger` channel (buffer 1), the `extend` flag, the `retryRefused` flag, and the `syncRequest` copy taken in `beginSync`. `keepRequest` and `startRun` put pieces back when a sync fails to start. `FetchAnotherYear` reads progress from the DB while holding the mutex.

## F6. "Fetch another year" adds much of the logic

`Progress` has four extension fields (`ActivitiesExtendTo`, `ActivitiesResumeAt`, `HealthExtendTo`, `HealthResumeAt`) next to the two `DoneTo` marks. The `phase` struct holds pointers into `Progress`. The extension touches `extend`, `endFetchedExtension`, `limit`, `phase.done`, `retryFailedChunk` (its `day > extendTo` case), `moveMarksToWindow` (the `resumeAt` case), `catchUpRefused` (picks `resumeAt` as the end) and `FetchAnotherYear` (waits for the backfill).

## F7. Three retry paths and two "already tried" sets

- `retryDone`: failed chunks behind a phase's mark.
- `catchUpRefused`: the history of a health type Garmin refused and now gives again.
- `splits`: runs needing splits, with given-up runs counted as tried.
- In-sync sets: `attempted` (string keys) and `tried` (run ids).

## F8. Failure keys are strings parsed back

Keys are `prefix + day` or `splits: + id`. Code reads them back with `strings.TrimPrefix`, SQL `LIKE prefix%`, and SQL `SUBSTR` + `CAST` in `GetGivenUpSplits`. `DeleteFailures` returns the earliest key so `refuse` can cut the day out again.

## F9. Health items matched by index

`newSyncRun` builds `run.health.items` in `health.Types` order with one closure per type. `catchUpRefused` uses `run.health.items[index]` with the index from `health.Types`. They must stay in the same order.

## F10. Three ways to write a sync error

- `Worker.recordError`: logs and returns 0 if the write fails.
- `syncRun.recordError`: same, through the worker.
- `throttled` and `recordFailure` call `errorlog.Add` directly and return the store error, which stops the pass.

## F11. Counters of what was saved

`savedActivities` (map of ids), `savedDays` (map of days), `savedSplits` (int). They exist only to fill the `syncs` row. `fromDay` and `toDay` (`setWindow`) also exist only for that row.

## F12. Files

- Queries are split into one file per table (`progress_queries.go`, `refused_health_types_queries.go`, `synclog_queries.go`, `syncs_queries.go`), each with an internal and an external test file.
- `health.go` is 36 lines with one function.
- `sync.go` (431) and `worker.go` (470) hold most of the logic.

## F13. Stale comments

`record.go:136` and `sync.go:409` say `db.MaxAttempts`; it is `garminsync.MaxAttempts`. `sync.go:65` says "see db.Progress"; it is `garminsync.Progress`.

## What the package does (owner, 2026-12-18)

The main job is the sync from Garmin:

- It is batched: start from a date, get one batch; when the batch is full, ask for the next batch.
- Save every item in a batch. If an item fails, the batch fails, but not early: try to save every item, then report whether some failed.
- A failed item is retried at most 3 times.
- The items are activities and health data. Activities can have sub-items: runs have splits, so getting a run takes 2 requests.

"Fetch another year" goes away. It adds special cases. Instead there is a start date, and the feature is called "fetch history".

"Batch full, ask for the next batch" is done by the library (`garmin-connect`): it pages through activities and splits long health ranges into several requests. The sync never sees pages.

## New sync flow (owner, 2026-12-18)

What the owner said:

- Activities, sleep and the other health data don't need to sync together. Syncing them together causes much of the tangle.
- A sync takes a start date and an end date. The end date is always today. With no start date given, the start date is yesterday. On a fresh install the sync does nothing: the user picks a start date on the page, the fetch history fills in the past, and after that the normal sync works (owner, 2026-12-18). The first-sync 12-month backfill (`backfillMonths`) goes.
- HRV and VO2 max are unlikely to change once recorded. One catch-up request per missing piece of data is enough; no edits are expected.
- Activities and sleep can change after they are recorded. A daily catch-up that covers "day - 2" may be needed. Apart from that, the sync only adds what it has not seen yet.
- Daily summary: the current day is fetched again on every sync request. The first sync of a day also does a catch-up that fetches yesterday again, to get its late updates.
- Catch-up: it checks when the last sync was and pulls all missing data since then.
- Activities and sleep use the same catch-up as the daily summary, from the last sync's day. Kept simple for now.
- The first sync of a calendar day does the catch-up (see "catch-up" below for when a later sync is one too). Every later sync that day updates the entries for today only: activities, sleep (naps change today's entry) and daily summary.
- HRV and VO2 max are fetched only in the first sync of the day; they don't change within the day.
- HRV not received during the catch-up is requested again on later syncs (the watch may not have uploaded yet). Only today's HRV is asked again (Garmin dates last night's HRV with today's date; checked on the owner's data, 2026-12-18). Once the day has passed, it is ignored.
- Splits are fetched together with their run, not in a separate job. When a run is fetched again, its splits are fetched again only if its distance, duration or type changed from the stored entry (type: an activity's type can be edited in Garmin Connect, for example a walk changed to a run); otherwise the old splits stay. This is the check `activities.hasActivityChanged` already does.
- No per-type "done to" marks. Each type's catch-up starts from that type's last successful catch-up, read from the sync log (the newest catch-up row where that type succeeded, by the sync's start time). This replaces "the last sync time is enough" (changed 2026-12-18: a type that keeps failing needs its own start).
- An item is one piece of data: one activity (the activity and its splits), one sleep, one HRV, one daily summary, and so on.
- If a range request fails (for example all sleep from the last sync's day to today), that type fails (sleep fails).
- Each sync row gets a boolean column: whether it is a catch-up. When a new sync is created, it checks whether there was a successful catch-up today; if not, this sync is a catch-up. So a failed catch-up is done again by the next sync, and a later "today only" sync can't hide it. The catch-up range of each type starts from that type's last successful catch-up.
- A repeated catch-up retries only what failed in the last catch-up. If only sleep failed, later syncs that day retry only the sleep catch-up; the other types already succeeded.
- The `syncs` table is renamed to `sync_log` and gets a `catchup` boolean column.
- Per-type results go in a new `sync_log_detail` table: `sync_id`, `item_type`, and a flag for failed or succeeded. When a sync starts, it adds a row for every type it will fetch, all failed, and sets each to succeeded as it succeeds. The types follow the Garmin endpoints the sync calls (today: activities with their splits (`Series`), daily summary, sleep, HRV, VO2 max). (Chosen over a column per type on `sync_log`, 2026-12-18.)
- `sync_log_detail` also gets a `retry` boolean: a failure that is not permanent. Succeeded: success true. Permanent failure: success false, retry false. Throttle (429): success false, retry true. The next sync retries that type; after a throttle it starts by itself after 5 minutes, as today. Later (owner, 2026-12-18): a server-side background sync is likely to be added; when it is, the 5-minute restart after a throttle goes. Not part of this change. The "last 3 catch-ups failed" rule counts only permanent failures (success and retry both false). Rows are prefilled as success false, retry false.
- Stop button: all failed rows of the stopped sync are set to retry, so they don't count as permanent failures. This includes a type that already failed for real earlier in the same sync; no workaround for that (a sync left to run 3 times still counts its real failures).
- Only one sync runs at a time, so at startup there is at most one unfinished sync: the previous one. `GetOpenSyncs` (which suggests several) is renamed to get the previous sync. A sync is finished when its `ended_at` is set, failed or not (no new column); failures are in `sync_log_detail`. If the previous sync is not finished (interrupted), it is retried at startup. Its failed rows are set to retry, as with stop: a crash doesn't count as a permanent failure.
- Sync log rows must be kept: they hold each type's last successful catch-up.
- Activities batch: the sync goes over each activity Garmin returns.
  - Not in the database yet: store it; if it is a run, get its splits.
  - Already in the database: the activity is updated every time (as `activities.Upsert` does today). `hasActivityChanged` decides whether the splits are fetched again.
  - A failed splits request fails the whole batch, but not right away: every activity is processed, then the errors that happened are returned together. Each is written to `errors`, and the activities row in `sync_log_detail` stays failed.
- Deleted activities: the catch-up deletes stored activities in its range that Garmin no longer returns (as `activities.ReplaceBetween` does today). Later "today only" syncs don't delete; an activity deleted today goes at the next day's catch-up, whose range includes today.
- No tracking of which activities failed. If activities turn out missing, the error log is checked by hand.
- No workaround for one item that always fails: we don't know yet how Garmin fails. It is handled once such a failure has been seen (see `docs/future-issues.md`).
- Fetch history is a sync with a start date in the past. It goes over all activities, then all sleep, then the other health metrics (changed 2026-12-18: health types first, activities last, as in a sync). The 29-day chunks go: each data type is fetched on its own, in the shape its Garmin endpoint uses, with its own checkpoint (the last activity date received, the last sleep date, and so on).
- Fetch history table (chose shape A of two Claude offered, 2026-12-18; it replaces `sync_progress`): one row per data type, with `item_type`, `from_day`, `to_day` and `checkpoint`. `from_day` is the start date picked, `to_day` the day the fetch was asked. All types walk forward from `from_day` (activities by calendar month, see below). A type is done when its checkpoint reaches its far end. A new fetch history replaces the rows. Results and errors go to `sync_log`, `sync_log_detail` and `errors`, as for any sync. Shape B (a `history_fetch` table plus a per-type progress table, keeping every fetch) was not chosen: only one fetch history runs at a time.
- Garmin status codes (owner, from the endpoint docs, 2026-12-18; the endpoints are poorly documented):
  - Activities: 200 success; 400 activity id missing or invalid; 401 authentication error; 403 the caller is not authorized for this activity; 404 does not exist; 500 unexpected server error. Activity workouts also give 403 for "not authorized".
  - 403 is always a permissions error and looks permanent.
  - HRV: 200 with data, or 204 with no data. The library already turns 204 into "no data", not an error (`garmin-connect` `client.go:195`).
- The 403 handling in today's code (`refused_health_types`, `retry_refused.go`) came from a guess in the stage 2 design, not from a 403 seen in real data.
- 403 gets no workaround and the sync does not carry on without the data it needs: any 403 (HRV, any other type, one activity) is a hard failure. A 403 on HRV means the app cannot work. A 403 stops the sync like a 401 does today (until restart; not shown on the page while the status panel is removed), with its own state: `permissions_error`. No refused health types or refused activity kinds: the app must be able to read all this data. If Garmin does gate some of it, that case gets its own fix once it is seen. `refused_health_types` and `retry_refused.go` go.
- No per-item fail count (`sync_failures` and its 3 tries per item go). Retries and the 3-tries limit are per type, through the sync log. Errors are still written to `errors`.
- A type whose last 3 catch-ups within the same calendar day all failed (3 last consecutive failures, read from the log) is skipped for the rest of that day. The next day it is tried again, with 3 new tries. Its start stays at its last successful catch-up.

### Sketch (NOT DECIDED: drawn by Claude from the points above)

```mermaid
flowchart TD
    ask[Sync asked] --> first{"Successful catch-up today?<br/>(sync_log.catchup + sync_log_detail)"}
    first -- no --> catchup["Catch-up, only types not yet OK today<br/>each from its last OK catch-up to today<br/>activities, sleep, daily summary"]
    first -- yes --> later[Later syncs of the day]
    note["Activities: each run's splits are fetched with the run"]
    later --> today["Fetch today again<br/>activities, sleep, daily summary"]
    first -- no --> fixed["HRV, VO2 max: fetch each missing piece once"]
    later --> hrvagain["Today's HRV not received yet: ask again"]
    hrvagain --> save
    catchup --> save[Save every item; report which failed]
    today --> save
    fixed --> save
    save --> retry["Failed type: retried by the next catch-up<br/>skipped for the day after its last 3 catch-ups today failed"]
```

Each data type runs on its own; one type's failure does not hold back another (follows from the per-type rows in `sync_log_detail`).

### Open points (not decided)

- Fetch history and the catch-up start (owner, 2026-12-18): when a fetch history finishes, it adds what the sync needs to start right: each type's last sync date is set to the last date the fetch history processed for it.
- Fetch history, activities (owner, 2026-12-18): batched by calendar month, from the start date the user picked, one month after the other, up to the present day. The order Garmin returns activities in doesn't matter. A month's batch is complete when Garmin returns fewer than 99 items. The activities checkpoint moves only once a whole month is complete. Health types are split by calendar month too, each with its own checkpoint (owner, 2026-12-18). (This replaces "activities walk back from `to_day`".) Note: the library already pages (99 per page by default) until it gets an empty page, so the sync gets the whole month in one call and never sees a page.
- When a fetch history finishes, a successful catch-up row is added to `sync_log` (with a succeeded `sync_log_detail` row per type). Its time is the fetch history's start (the day it was asked, `to_day`), not its finish (owner, 2026-12-18). The next catch-up of each type starts from there, so the days between the fetch history's start and now are fetched again by the normal catch-up, even if the fetch history took days. A fetch history that takes days is not expected.
- Existing install (owner, 2026-12-18): only the owner's install on this computer has data. It starts fresh, as an experiment; a backup of the current database is kept to query and compare later. "Fresh" means the whole database, chats and memories included; memories are added again by hand.

- Chat's "data fresh" (`LastSyncDone`, read by `internal/chats` for the system prompt and saved on each message with `LastSyncID`): fresh when the last sync succeeded (owner, 2026-12-18): it ended and every `sync_log_detail` row it has succeeded. A type skipped for the day after 3 failures has no row in later syncs, so the data reads as fresh while that type is missing; accepted, since the chat can't fix a sync that can't run.

Not handled on purpose: Partial results on a failed range request are not handled: we have never seen what these endpoints return with an error (see `docs/future-issues.md`).

## How it gets built (owner, 2026-12-18)

- A new package, `internal/syncer` (first `internal/sync`, then `internal/replicate`; `sync` clashes with Go's standard package, and `replicate` didn't match the "sync" names of the tables. `syncer` was Claude's pick, chosen by the owner), is built next to `internal/garminsync`. Both stay in the repo for a while so the old and new code can be compared side by side.
- The migrations for the new tables are added too.
- After the two have been compared, `internal/garminsync` is removed.

- `internal/syncer` is wired into `main.go`. `internal/garminsync` stays only for the owner's own inspection: it is not run and keeps no backward compatibility with the new tables.
- The plug-in point in `main.go` stays small (the feature already sits behind a small surface: `garminsync.Start(env, model, garmin)` and the `Status` that `chats` reads).

- `internal/garminsync`'s tests are skipped while it stays (owner, 2026-12-18). How: `make test-go` leaves the package out of its package list (`go list ./... | grep -v internal/garminsync`); Claude's call, see `docs/decision-log.md`.

- The data page: a new date input picks the date the fetch history starts from (owner, 2026-12-18). Only one fetch history at a time: a new one can't start while one is running. The request to start one returns an error saying a fetch history is already running, and the page shows it. The whole status panel (`web/src/features/data/StatusPanel.tsx`) is removed for now, state line included; the UI is temporary and the panel comes back later. Until then a 401 or 403 is not shown on the page (it is in the server log and `errors`).
