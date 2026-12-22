# New `syncer` package: design

Status: approved by the owner, 2026-12-18. Built from the brainstorm recorded in `docs/designs/2026-12-18-garminsync-simplify-findings.md`. Every rule here is the owner's unless it sits under "Claude's calls" at the end.

## Why

`internal/garminsync` is about 1,950 lines of code (4,500 of tests) for ideas that are simple. Activities, sleep and the other health types are synced together in fixed 29-day chunks, with marks, per-item failure counts, refused types and a "fetch another year" mode spread across many functions. The goal is a clear line between what each part does, and no job spread across many functions.

## Goals

- Each data type syncs on its own; one type's failure doesn't hold back another.
- A daily catch-up, plus a light "today only" sync for the rest of the day.
- Failures and retries tracked per type in the sync log, not per item.
- "Fetch another year" replaced by "fetch history" from a date the user picks.
- A new package next to the old one, so the owner can compare them.
- Modular types: more data types may be synced later; adding one must not mean touching many moving parts (owner, 2026-12-18). For now each type's sync code stays modular and separate. No shared "type" abstraction is built now; it is added together with the next new type.

## Non-goals

- A server-side background sync (likely later; it will remove the 5-minute restart after a throttle).
- The data page's status panel (removed for now; it comes back later).
- A page telling the user the history fetch isn't complete (likely later). Until then a cut-off fetch history is started again by hand.
- Handling for errors Garmin has never been seen to return: one activity that always fails, partial results from a failed range request (both in `docs/future-issues.md`).
- Keeping `internal/garminsync` working or compatible.
- Keeping today's database in use: the owner's install starts fresh; the old file stays as a backup.
- A script to carry old chats and memories into the new database (likely later). 

## Anti-goals

- Workarounds for Garmin gating data: no refused types or refused activity kinds. If the app can't read the data it needs, the sync stops.
- Per-item failure tracking.

## Approaches

- **Chosen (owner):** build a new package, `internal/syncer` (not `sync`, which clashes with Go's standard `sync` package; `syncer` keeps the "sync" word used by the tables), next to `internal/garminsync`. Wire the new one into `main.go`; keep the old one only to read and compare, then delete it.
- **Not chosen:** refactor `internal/garminsync` in place. The old and new code would never be side by side to compare.

## Data types

The types follow the Garmin calls the sync makes:

| Type | Garmin call (via `garminconnector`) | Changes after it is recorded? |
|---|---|---|
| activities | `Activities(from, to)`; `DownloadActivity(id)` for runs (see "Splits are not fetched for now") | yes |
| sleep | `SleepRange` | yes (naps change today's entry) |
| daily summary | `DailySummaries` | yes, during the day |
| HRV | `HRVRange` | no |
| VO2 max | `VO2Max` | no (a day's delay after a run is fine) |

Garmin dates last night's HRV with today's date (checked on the owner's data). A day with no data comes back as no entry (HTTP 204 for HRV, which the library turns into an empty result).

## The sync

A sync is asked for by the page (app open, timer, refresh, new chat) or by the server at start. Only one sync runs at a time.

### Catch-up or "today only"

When a sync starts, it reads `sync_log` and `sync_log_detail`:

- **Catch-up:** if a type has no successful catch-up today, this sync is a catch-up for it. The sync row gets `catchup = true`.
  - activities, sleep, daily summary: fetched from that type's last successful catch-up to today.
  - HRV, VO2 max: fetched from that type's last successful catch-up to today; each missing day is fetched once.
  - A repeated catch-up (an earlier one today failed) fetches only the types that failed; the types that already succeeded today are left out.
- **Today only:** every later sync of the day fetches today again for activities, sleep and daily summary. HRV is asked again only for today's date, only while today's HRV hasn't arrived; once the day has passed it is ignored. VO2 max is only fetched once per day.

A catch-up is one job per type over its whole range; it keeps no progress inside the range. A type that fails partway (a 429 after a long gap, say) is fetched again from its last successful catch-up next time; the days already stored stay. Accepted: it only costs repeated requests after a long gap (owner, 2026-12-18).

A type's last successful catch-up is the start time of the newest catch-up sync in which that type's `sync_log_detail` row succeeded.

### Fresh install

With no successful catch-up at all, the sync does nothing. The user picks a start date on the data page; the fetch history fills in the past and records a catch-up (see "Fetch history"); after that the normal sync works.

### Activities

**Splits are not fetched for now** (owner, 2026-12-18): Garmin removed the activity details endpoint (`/activity-service/activity/{id}/details`, every run gets 404). The sync and fetch history only store the activities; the stored splits, the splits route and `get_activity` stay. Splits from the activity file (FIT) are looked at next. The splits rules below are on hold until then. **Superseded** by `docs/designs/2026-12-22-stored-fit-files-design.md`: the sync downloads each run's FIT file, stores it and reads its laps into splits.

The sync goes over each activity Garmin returns for the range:

- Not stored yet: store it; if it is a run, fetch its splits.
- Already stored: update it every time (as `activities.Upsert` does). Fetch its splits again only if its distance, duration or type changed (the check `activities.hasActivityChanged` does).
- A catch-up also deletes stored activities in its range that Garmin no longer returns (as `activities.ReplaceBetween` does). A "today only" sync doesn't delete; an activity deleted today goes at the next day's catch-up.
- A stored run with no splits yet gets its splits fetched again, even when unchanged (owner, 2026-12-18): a failed splits request is then retried by the next catch-up, without per-item tracking.
- A failed splits request doesn't stop the loop: every activity is processed, then the errors are returned together. Each error is written to `errors`, and the activities type fails for this sync.

### Health types

Each health type is one range request. If it fails, the type fails. Each day returned is upserted (`health.UpsertDay`).

## Failures and retries

Each sync row has one `sync_log_detail` row per type it will fetch, added when the sync starts with `success = false`, `retry = false`.

| Result | `success` | `retry` |
|---|---|---|
| Succeeded | true | false |
| Failed (any Garmin or store error) | false | false |
| Throttled (HTTP 429) | false | true |
| Cut off by the stop button or a restart | false | true |

- Every error is written to `errors` (`type = "sync"`, `link_id` = the sync's id).
- A type whose last 3 catch-ups today all failed with `retry = false` is skipped for the rest of the day; the next day it gets 3 new tries. Its catch-up start stays at its last successful catch-up.
- **Throttle (429):** the type is marked retry, the state is `throttled`, and the worker starts the next sync by itself after 5 minutes (as today). Pressing stop during the wait does nothing: the restart still happens (owner, 2026-12-18).
- **401:** the sync stops until restart, state `key_rejected` (as today).
- **403:** the sync stops until restart, state `permissions_error`. No workaround, for any type or any single activity. On purpose: a refused type must be noticed and debugged, not skipped (owner, 2026-12-18).
- **Stop button:** the sync ends; all its failed rows are set to retry (including a type that failed for real earlier in the same sync).
- **Restart:** at startup the worker reads the previous sync. If it never ended (`ended_at` is NULL), its failed rows are set to retry, the row is closed, and a sync starts. Only one sync can be unfinished, so `GetOpenSyncs` becomes a single "previous sync" read.

## Fetch history

Started from a date input on the data page. Only one runs at a time: asking for one while one is running returns an error saying so, and the page shows it.

- It is a sync with a start date in the past. It goes over sleep, daily summary, HRV and VO2 max first, then activities (owner, 2026-12-18: health is faster; the same order as a sync). Results and errors go to `sync_log`, `sync_log_detail` and `errors` like any sync.
- **Activities:** by calendar month, from the start date up to today. The checkpoint moves only after a whole month is stored. The library pages through each month (99 per page) until an empty page, so one call returns the month.
- **Health types:** also by calendar month, each type on its own, from the start date to `to_day` (the day the fetch history was asked). Each type's checkpoint moves only after a whole month is stored.
- Stop, throttle or restart: the next run resumes each type from its checkpoint.
- **When every type is done:** a successful catch-up row is added to `sync_log`, with a succeeded `sync_log_detail` row per type, dated at the fetch history's start (`to_day`). The next catch-up fetches from there, so the days between the fetch history's start and its end are fetched again by the normal sync.

### Kept fetch history requests

Added 2026-12-18 after the stage review (finding 6); record in `docs/designs/2026-12-18-fetch-history-requests-findings.md`. All owner decisions:

- Every request is kept for good, so the app knows how far back a fetch was ever tried. Nothing deletes `fetch_history` rows: not a new start, not a finish.
- `fetch_history_id` tells requests apart: the time the request was made, in milliseconds since 1970 (`<table_name>_id` naming). The key is (`fetch_history_id`, `item_type`).
- `ended_at` (time text, as `sync_log.ended_at`) is empty while a request is unfinished. The finish step sets it on all of the request's rows, in the transaction that writes the catch-up row. While unfinished, each type's checkpoint still tells whether that type is done.
- Resume and the run read only the newest request (highest `fetch_history_id`). If there is none, or it has ended, resume answers 409 `nothing_to_resume`. A new start adds a request; an older unfinished one stays and is never resumed.
- The gap from review finding 6 stays: days a type missed before a later fetch history's start date are not fetched. The UI, designed later, will show how far back history goes. No route reads the kept requests yet.
- Not handled: a clock set back ("don't set back the clock"); two requests in the same millisecond (won't happen).
- Migration 12 itself changes (never released).

## Tables

| Table | Change |
|---|---|
| `syncs` | renamed `sync_log`; new column `catchup` (boolean). `ended_at` NULL means not finished. |
| `sync_log_detail` | new: `sync_id`, `item_type`, `success`, `retry` |
| `fetch_history` | new: one row per request and type: `fetch_history_id`, `item_type`, `from_day`, `to_day`, `checkpoint`, `ended_at`. Rows are kept for good (see "Kept fetch history requests"). |
| `sync_progress` | dropped |
| `sync_failures` | dropped |
| `refused_health_types` | dropped |

`sync_log` rows are never deleted: they hold each type's last successful catch-up.

## Package and wiring

- New package `internal/syncer`, wired into `main.go` in place of `garminsync.Start(env, model, garmin)`. `internal/chats` reads its `Status` the same way it reads `garminsync.Status` now.
- Chat's "data fresh" (`LastSyncDone`): true when the last sync ended and every `sync_log_detail` row it has succeeded. A type skipped for the day has no row, so it doesn't make the data stale; accepted.
- Routes: `POST /api/data/fetch-year` goes; a fetch history route takes the start date. Sync, stop and status stay.
- `internal/garminsync` stays in the repo, unwired, for comparison. Its tests are left out of `make test-go`. It is deleted after the comparison.

## Web

- Order of work in a sync: sleep, daily summary, HRV, VO2 max, then activities (owner, 2026-12-18: health is faster).
- Worker states: `not_connected`, `idle`, `syncing`, `throttled`, `key_rejected`, `permissions_error`. One `idle` state, no `up_to_date` (owner, 2026-12-18); whether the last sync succeeded is the status's "last sync done" flag.
- The status panel (`web/src/features/data/StatusPanel.tsx`) is removed, state line included. Until it comes back, a 401 or 403 shows only in the server log and `errors`.
- A date input on the data page starts a fetch history from the picked date, and shows the error when one is already running.

## Fresh start

The owner's database (the only install with data) is not deleted: it is kept as a backup, to query and compare later. The app starts from an empty database, chats and memories included.

A one-time script to carry over data worth keeping (old chats, memories) is likely later. It is not part of this redesign.

## Claude's calls (not discussed; check these)

1. **VO2 max on a catch-up** uses the same "from the last successful catch-up" range as the other types, and HRV's "ask again for today" uses today's date only on "today only" syncs.
2. **Startup sync:** the server still starts a sync at start (trigger `server_start`), after closing an unfinished previous sync.
3. **Status route** (`GET /api/data/sync-status`) stays for the page's Refresh button and activity list; it drops `skippedItems`, `unavailable` and `historyFrom`, and `lastSyncAt` becomes the end of the last successful sync.
4. **`sync_log_detail.item_type` values** match the health type names in `internal/health` (`daily`, `sleep`, `hrv`, `vo2max`) plus `activities`.
5. **Fetch history and normal syncs** share the one-sync-at-a-time rule: while a fetch history runs, a sync request is refused, as when any sync runs.
6. **A fetch history the worker can't take now is refused with a reason** (owner, 2026-12-18): throttled before the retry time → 409 `throttled`; key rejected → 401 `key_rejected`; access denied → 403 `permissions_error`; no Garmin key → 401 `not_connected`; a sync request waiting in the queue → 409 `sync_queued`. The body is `{"error", "code"}`, as for `history_running`. A start date after today gets 400 `{"error": "bad date", "code": "bad_date"}`, and the data page shows "bad date"; a later UI design keeps the date picker from offering future dates. While the state is `syncing` the data page says "Syncing…" (for a fetch history too) and the fetch history buttons are disabled, as they are during the throttle wait. A sync that partly fails doesn't reload the activity list; reopening the page does (owner, 2026-12-18).
7. **Garmin request count** (`RequestCount`, `RequestsSoFar` in error details) is kept in the error detail, as today.
