# garminsync and syncer, side by side

A comparison of the old sync (`internal/garminsync`, no longer wired in) and the new one (`internal/syncer`), as the code stands on 2026-12-18. Line counts leave out tests.

## Size

| | garminsync | syncer |
|---|---|---|
| Code files | 13 | 12 |
| Code lines | 1,954 | 1,407 |
| Test lines | 4,485 | 2,782 |
| Biggest files | `worker.go` 470, `sync.go` 431, `record.go` 189 | `log_queries.go` 243, `worker.go` 224, `history.go` 192 |
| Exported names | about 30 (queries, `Progress`, `Sync`, `SyncEnd`, triggers, `New`, `Run`, `FetchAnotherYear`, …) | `Feature`, `Start`, `Status`, the `State…` constants, `Worker.Sync/Stop/FetchHistory/Status` |

## Flow of one sync

### garminsync

One `syncRun` struct (about 20 fields) carries the whole sync: progress marks, the window, two chunked phases, maps of attempted items, tried splits and refused types, counters, and the stop error. A sync is one long pass that fetches everything in 29-day chunks, in two phases, then splits for all runs.

```mermaid
flowchart TD
    Run["Worker.Run"] --> CC["closeCrashedSyncs"]
    Run --> LR["loadRefused<br/>(refused health types)"]
    Run --> S["worker.sync(trigger)"]
    S --> BS["beginSync<br/>(state, refused, extend?)"]
    S --> RS["recordStart → StartSync (syncs row)"]
    S --> SR["startRun → syncRun.start"]
    SR --> GP["GetProgress (sync_progress)"]
    SR --> EXT["extend (Fetch another year:<br/>BackfillFrom − 12 months, resumeAt, extendTo)"]
    SR --> MM["moveMarksToWindow + setWindow"]
    S --> P["run.pass (loop)"]
    P --> A["chunkPhase(activities)<br/>29-day chunks after mark"]
    P --> H["chunkPhase(health)<br/>per type per chunk"]
    P --> SP["splits (all runs without splits)"]
    A & H --> FI["fetchItem → failed →<br/>RecordFailure (sync_failures, 3 tries)"]
    H --> RF["refuse → refused_health_types"]
    P -- "429" --> WT["waitOutThrottle (5 min, same sync)"] --> P
    S --> F["finish → outcome / ranToEnd<br/>FinishSync, SetProgress (marks, LastSyncAt)"]
```

### syncer

Each step is its own function with a small input. The worker plans a list of jobs, one per data type, then runs them in order. Fetch history is a separate run with its own table.

```mermaid
flowchart TD
    Run["Worker.run"] --> CP["closePreviousSync<br/>(open row → retry + 'interrupted')"]
    Run --> ES["executeSync(trigger)"]
    ES --> PS["planSync"]
    PS --> TH["getTypeHistory per type<br/>(last catch-up, failures today)"]
    PS --> HD["health.HasDay(hrv, today)"]
    PS --> PJ["planJobs (pure function)"]
    ES --> SS["startSync<br/>(sync_log + sync_log_detail rows)"]
    ES --> J["for each job"]
    J --> FH["fetchHealth (one range request)"]
    J --> FA["fetchActivities<br/>(list, store, splits per run needing them)"]
    FH & FA --> FL["failed → errors row<br/>(throttled / key_rejected / permissions_error / failed / store)"]
    J --> SR["setResult(success)"]
    ES --> FR["finishRun<br/>throttle → retry + wait 5 min + new sync<br/>401/403 → stopped until restart<br/>stop → retry"]
    Run --> EF["executeFetchHistory"]
    EF --> GH["getHistory (newest request)"]
    EF --> WM["walkMonths per type<br/>(month by month, setCheckpoint)"]
    EF --> FF["finishFetchHistory<br/>(catch-up row + ended_at)"]
```

## Tables

| garminsync | syncer |
|---|---|
| `syncs`: one row per sync, with window and counts (`from_day`, `to_day`, `activities`, `health_days`, `splits`) | `sync_log`: the same table renamed, plus `catchup`; the count columns stay unused |
| `sync_progress`: one row with marks per phase, backfill start, pending "fetch another year" jumps, last sync times | gone; each type's progress is read from `sync_log` + `sync_log_detail` |
| `sync_failures`: attempts per item (chunk or run), up to 3 | gone; `sync_log_detail` holds `success` and `retry` per type per sync, and the 3-a-day rule counts those rows |
| `refused_health_types`: types Garmin refused, and from when | gone; a 403 stops the sync (`permissions_error`) |
| — | `fetch_history`: one row per request and type, with checkpoint and `ended_at`, kept for good |

## What changed in how it works

| | garminsync | syncer |
|---|---|---|
| Unit of work | a 29-day chunk of activities, or of one health type | one data type over a day range |
| Order | activities, health, then splits for all runs | sleep, daily, HRV, VO2 max, activities; splits inside activities |
| First run | backfills the last 12 months by itself | nothing until the user runs a fetch history |
| Older history | "Fetch another year": 12 months more, by jumps in the marks | fetch history from any date, month by month per type, resumable |
| Later syncs | refetch a window back to the last complete sync | first sync of the day catches up per type; later ones fetch today only (no VO2 max; HRV until stored) |
| Retries | per item, 3 tries, tracked in `sync_failures` | per type per day: skipped after 3 real failures in today's catch-ups |
| Throttle (429) | waits 5 minutes inside the same sync | ends the sync (types → retry), waits 5 minutes, starts a new sync |
| 403 | the health type is refused and skipped | the whole sync stops until restart |
| Splits | separate pass over every run without splits, with failures tracked per run | fetched while storing activities, for each listed run that has none |
| Where the state lives | `syncRun` fields + `sync_progress` + worker fields (`refused`, `unavailable`, `skipped`, `lastSyncAt`) | the database rows; the worker keeps only `state`, `retryAt` and the stop function |
| Status sent to the page | state, retry time, last sync, skipped items, unavailable types, counts, splits progress, history start | state, retry time, last successful sync end |

## Files, matched

| Concern | garminsync | syncer |
|---|---|---|
| Wiring | `feature.go` | `feature.go` |
| Routes | `routes.go` | `routes.go` |
| Worker loop, state | `worker.go` | `worker.go` |
| One sync | `sync.go`, `window.go`, `retry_refused.go` | `plan.go`, `sync.go`, `days.go` |
| Fetch and store | `sync.go` (`activityChunk`), `health.go`, `splits.go` | `activities.go`, `health.go` |
| Failures and errors | `record.go`, `synclog_queries.go` | `failures.go` |
| Sync rows | `syncs_queries.go` | `log_queries.go` |
| Progress | `progress_queries.go`, `refused_health_types_queries.go` | — |
| History | (inside `sync.go`: `extend`, marks) | `history.go`, `history_queries.go` |
