# garminsync: functions, files and callers

Generated from the code at the commit that adds this file. The call map came from a type-checked scan of every package in the module, production code only (tests are left out). A caller is any function that calls the function or passes it as a value (for example a route handler in a `Routes` map).

**How to read the diagram:** each box is a file, each node a function (`Type.method` for methods). An arrow goes from the caller to the function it calls. Callers outside `garminsync` are on the left. The tables below the diagram say what each function does and who calls it.

## Diagram

```mermaid
flowchart LR
    subgraph outside["outside garminsync"]
        x0["cmd/vibe-training.startFeatures"]
        xchats["chats (interface)"]
        xserver["server.New (interface)"]
    end
    subgraph feature_go["feature.go"]
        f0["Feature.Shutdown"]
        f1["Feature.Status"]
        f2["Start"]
    end
    subgraph health_go["health.go"]
        f3["syncRun.healthChunk"]
    end
    subgraph progress_queries_go["progress_queries.go"]
        f4["GetProgress"]
        f5["SetProgress"]
    end
    subgraph record_go["record.go"]
        f6["Worker.closeCrashedSyncs"]
        f7["Worker.closeSync"]
        f8["Worker.recordError"]
        f9["Worker.recordStart"]
        f10["itemDetail.String"]
        f11["syncRun.end"]
        f12["syncRun.keyRejected"]
        f13["syncRun.recordError"]
        f14["syncRun.recordFailure"]
        f15["syncRun.syncError"]
        f16["syncRun.throttled"]
    end
    subgraph refused_health_types_queries_go["refused_health_types_queries.go"]
        f17["DeleteRefused"]
        f18["GetRefusedHealthTypes"]
        f19["RefuseFrom"]
        f20["SetRefusedFrom"]
    end
    subgraph retry_refused_go["retry_refused.go"]
        f21["syncRun.catchUp"]
        f22["syncRun.catchUpChunk"]
        f23["syncRun.catchUpRefused"]
        f24["syncRun.refuse"]
    end
    subgraph routes_go["routes.go"]
        f25["Feature.Routes"]
        f26["Feature.fetchYear"]
        f27["Feature.stopSync"]
        f28["Feature.sync"]
        f29["Feature.syncStatus"]
        f30["nonNil"]
        f31["syncStatusBody"]
        f32["timePtr"]
    end
    subgraph splits_go["splits.go"]
        f33["SplitsItem"]
        f34["syncRun.runSplits"]
        f35["syncRun.splits"]
    end
    subgraph sync_go["sync.go"]
        f36["newSyncRun"]
        f37["phase.done"]
        f38["scanSync"]
        f39["syncRun.activityChunk"]
        f40["syncRun.chunkAfterMark"]
        f41["syncRun.chunkPhase"]
        f42["syncRun.complete"]
        f43["syncRun.deleteSplitFailures"]
        f44["syncRun.endFetchedExtension"]
        f45["syncRun.extend"]
        f46["syncRun.failed"]
        f47["syncRun.fetchChunk"]
        f48["syncRun.fetchItem"]
        f49["syncRun.firstDay"]
        f50["syncRun.limit"]
        f51["syncRun.markSynced"]
        f52["syncRun.moveMarksToWindow"]
        f53["syncRun.nextPhaseChunk"]
        f54["syncRun.pass"]
        f55["syncRun.retryDone"]
        f56["syncRun.retryFailedChunk"]
        f57["syncRun.start"]
    end
    subgraph synclog_queries_go["synclog_queries.go"]
        f58["DeleteFailure"]
        f59["DeleteFailures"]
        f60["GetGivenUpSplits"]
        f61["GetRetryableItems"]
        f62["GetSkippedItemCount"]
        f63["RecordFailure"]
    end
    subgraph syncs_queries_go["syncs_queries.go"]
        f64["FinishSync"]
        f65["GetLastSync"]
        f66["GetOpenSyncs"]
        f67["GetSyncs"]
        f68["StartSync"]
    end
    subgraph window_go["window.go"]
        f69["addDays"]
        f70["dayOf"]
        f71["earlierMark"]
        f72["formatDay"]
        f73["nextChunk"]
        f74["parseDay"]
        f75["span.request"]
        f76["syncRun.setWindow"]
        f77["windowStart"]
    end
    subgraph worker_go["worker.go"]
        f78["New"]
        f79["Worker.FetchAnotherYear"]
        f80["Worker.Run"]
        f81["Worker.Status"]
        f82["Worker.Stop"]
        f83["Worker.Sync"]
        f84["Worker.askLocked"]
        f85["Worker.beginSync"]
        f86["Worker.canSyncLocked"]
        f87["Worker.endSync"]
        f88["Worker.finish"]
        f89["Worker.keepRequest"]
        f90["Worker.loadRefused"]
        f91["Worker.logUnlessStopped"]
        f92["Worker.markAvailable"]
        f93["Worker.markUnavailable"]
        f94["Worker.outcome"]
        f95["Worker.ranToEnd"]
        f96["Worker.setLastSyncAt"]
        f97["Worker.setState"]
        f98["Worker.startRun"]
        f99["Worker.sync"]
        f100["Worker.throttleEnd"]
        f101["Worker.updateSkipped"]
        f102["Worker.waitOutThrottle"]
    end
    x0 --> f0
    x0 --> f2
    f36 --> f3
    f29 --> f4
    f79 --> f4
    f57 --> f4
    f44 --> f5
    f51 --> f5
    f53 --> f5
    f57 --> f5
    f80 --> f6
    f6 --> f7
    f88 --> f7
    f6 --> f8
    f13 --> f8
    f99 --> f9
    f12 --> f10
    f14 --> f10
    f16 --> f10
    f88 --> f11
    f94 --> f11
    f95 --> f11
    f46 --> f12
    f88 --> f13
    f94 --> f13
    f95 --> f13
    f12 --> f13
    f46 --> f14
    f13 --> f15
    f14 --> f15
    f16 --> f15
    f46 --> f16
    f21 --> f17
    f90 --> f18
    f23 --> f18
    f3 --> f19
    f24 --> f19
    f22 --> f20
    f23 --> f21
    f21 --> f22
    f41 --> f23
    f3 --> f24
    f25 --> f26
    f25 --> f27
    f25 --> f28
    f25 --> f29
    f31 --> f30
    f29 --> f31
    f31 --> f32
    f43 --> f33
    f34 --> f33
    f35 --> f34
    f54 --> f35
    f99 --> f36
    f56 --> f37
    f67 --> f38
    f36 --> f39
    f53 --> f40
    f54 --> f41
    f95 --> f42
    f39 --> f43
    f53 --> f44
    f57 --> f45
    f39 --> f46
    f3 --> f46
    f34 --> f46
    f53 --> f47
    f22 --> f48
    f47 --> f48
    f56 --> f48
    f40 --> f49
    f76 --> f49
    f40 --> f50
    f56 --> f50
    f95 --> f51
    f57 --> f52
    f41 --> f53
    f99 --> f54
    f41 --> f55
    f55 --> f56
    f98 --> f57
    f39 --> f58
    f43 --> f58
    f3 --> f58
    f34 --> f58
    f24 --> f59
    f35 --> f60
    f55 --> f61
    f101 --> f62
    f14 --> f63
    f7 --> f64
    f81 --> f65
    f6 --> f66
    f9 --> f68
    f73 --> f69
    f75 --> f69
    f22 --> f69
    f45 --> f69
    f49 --> f69
    f52 --> f69
    f77 --> f69
    f57 --> f70
    f77 --> f70
    f52 --> f71
    f39 --> f72
    f22 --> f72
    f45 --> f72
    f47 --> f72
    f3 --> f72
    f52 --> f72
    f53 --> f72
    f24 --> f72
    f76 --> f72
    f57 --> f72
    f22 --> f73
    f40 --> f73
    f56 --> f73
    f21 --> f74
    f45 --> f74
    f49 --> f74
    f50 --> f74
    f56 --> f74
    f39 --> f75
    f3 --> f75
    f57 --> f76
    f52 --> f77
    f2 --> f78
    f26 --> f79
    f2 --> f80
    f1 --> f81
    f29 --> f81
    f27 --> f82
    f28 --> f83
    f79 --> f84
    f83 --> f84
    f99 --> f85
    f79 --> f86
    f84 --> f86
    f99 --> f87
    f99 --> f88
    f9 --> f89
    f98 --> f89
    f80 --> f90
    f6 --> f91
    f90 --> f91
    f9 --> f91
    f3 --> f92
    f24 --> f93
    f88 --> f94
    f94 --> f95
    f51 --> f96
    f57 --> f96
    f88 --> f97
    f99 --> f97
    f102 --> f97
    f99 --> f98
    f80 --> f99
    f88 --> f100
    f88 --> f101
    f99 --> f102
    xchats -.-> f1
    xserver -.-> f25
```

## Functions by file

### `feature.go`

| Function | What it does | Called by |
|---|---|---|
| `Feature.Shutdown` | Stops the worker, ending a running sync with its progress kept, and waits for it to return. | `cmd/vibe-training.startFeatures` |
| `Feature.Status` | Returns the worker's current state. | `chats` (through its `syncStatus` interface) |
| `Start` | Starts the sync worker and returns the feature. | `cmd/vibe-training.startFeatures` |

### `health.go`

| Function | What it does | Called by |
|---|---|---|
| `syncRun.healthChunk` | Stores healthType for chunk, unless Garmin refuses to provide it. | `newSyncRun` |

### `progress_queries.go`

| Function | What it does | Called by |
|---|---|---|
| `GetProgress` | Returns the saved progress, or the zero Progress if none. | `Feature.syncStatus`, `Worker.FetchAnotherYear`, `syncRun.start` |
| `SetProgress` | Saves progress, replacing the previous progress. | `syncRun.endFetchedExtension`, `syncRun.markSynced`, `syncRun.nextPhaseChunk`, `syncRun.start` |

### `record.go`

| Function | What it does | Called by |
|---|---|---|
| `Worker.closeCrashedSyncs` | Marks the syncs still open from before the restart as failed: the server stopped without closing them. | `Worker.Run` |
| `Worker.closeSync` | Closes the syncs row id with end, stamped now. | `Worker.closeCrashedSyncs`, `Worker.finish` |
| `Worker.recordError` | Stores syncError and returns its id, or 0 if it could not be stored. | `Worker.closeCrashedSyncs`, `syncRun.recordError` |
| `Worker.recordStart` | Opens run's syncs row and reports whether it could. | `Worker.sync` |
| `itemDetail.String` | Returns detail as JSON. | `syncRun.keyRejected`, `syncRun.recordFailure`, `syncRun.throttled` |
| `syncRun.end` | Returns the run's syncs row end with outcome and errorID. | `Worker.finish`, `Worker.outcome`, `Worker.ranToEnd` |
| `syncRun.keyRejected` | Logs and records a rejected key and returns errKeyRejected. | `syncRun.failed` |
| `syncRun.recordError` | Stores an error of the run and returns its id, or 0 if it could not be stored. | `Worker.finish`, `Worker.outcome`, `Worker.ranToEnd`, `syncRun.keyRejected` |
| `syncRun.recordFailure` | Counts a failed attempt at item, logs and records it. | `syncRun.failed` |
| `syncRun.syncError` | Returns an error of the run, stamped now. | `syncRun.recordError`, `syncRun.recordFailure`, `syncRun.throttled` |
| `syncRun.throttled` | Logs and records a throttle by Garmin and returns errThrottled. | `syncRun.failed` |

### `refused_health_types_queries.go`

| Function | What it does | Called by |
|---|---|---|
| `DeleteRefused` | Forgets healthType's missing history, once it is fetched. | `syncRun.catchUp` |
| `GetRefusedHealthTypes` | Returns, per health type Garmin refused, the first day whose data is still to fetch once Garmin provides it. | `Worker.loadRefused`, `syncRun.catchUpRefused` |
| `RefuseFrom` | Records that healthType's history from fromDay is still to fetch, keeping the saved day if it is earlier. | `syncRun.healthChunk`, `syncRun.refuse` |
| `SetRefusedFrom` | Saves fromDay as the first day of healthType still to fetch, replacing any earlier value. | `syncRun.catchUpChunk` |

### `retry_refused.go`

| Function | What it does | Called by |
|---|---|---|
| `syncRun.catchUp` | Fetches healthType's chunks from from to end, both YYYY-MM-DD, stopping at a failure or a new refusal. | `syncRun.catchUpRefused` |
| `syncRun.catchUpChunk` | Fetches healthType's chunk starting on day and saves the day after it as the next to fetch. | `syncRun.catchUp` |
| `syncRun.catchUpRefused` | Fetches the history of health types Garmin refused earlier and provides again: from the first day missed to the last day the health phase has done, saving the next day to fetch after each chunk. | `syncRun.chunkPhase` |
| `syncRun.refuse` | Stops requesting healthType for the rest of the sync and remembers the first day of its history still to fetch: from, or an earlier failed chunk of healthType, whose failures it forgets so they don't count as skipped. | `syncRun.healthChunk` |

### `routes.go`

| Function | What it does | Called by |
|---|---|---|
| `Feature.Routes` | Returns the sync's routes: its status, sync, stop sync and fetch another year. | `server.New` (through the `server.Feature` interface) |
| `Feature.fetchYear` | Handler for `POST /api/data/fetch-year`: asks the worker to fetch one more year of history; answers 202. | `Feature.Routes` |
| `Feature.stopSync` | Handler for `POST /api/data/sync/stop`: asks the worker to stop the running sync; answers 204. | `Feature.Routes` |
| `Feature.sync` | Handler for `POST /api/data/sync`: reads the trigger from the body, refuses unknown ones, asks the worker to sync; answers 204. | `Feature.Routes` |
| `Feature.syncStatus` | Only reads: the web app asks for a sync through POST /api/data/sync. | `Feature.Routes` |
| `nonNil` | Makes a nil slice encode as [] instead of null. | `syncStatusBody` |
| `syncStatusBody` | Is the JSON of GET /api/data/sync-status: an empty list, not null, and null for times not set. | `Feature.syncStatus` |
| `timePtr` | Returns nil for a zero time, else a pointer to it, so JSON shows `null`. | `syncStatusBody` |

### `splits.go`

| Function | What it does | Called by |
|---|---|---|
| `SplitsItem` | Is the failure item key for fetching a run's splits, as passed to RecordFailure and DeleteFailure. | `syncRun.deleteSplitFailures`, `syncRun.runSplits` |
| `syncRun.runSplits` | Fetches and stores one run's splits. | `syncRun.splits` |
| `syncRun.splits` | Fetches the splits of each run that needs them, newest first. | `syncRun.pass` |

### `sync.go`

| Function | What it does | Called by |
|---|---|---|
| `newSyncRun` | Returns the state of a new sync for worker. | `Worker.sync` |
| `phase.done` | Reports whether day, YYYY-MM-DD, is in the days phase has fetched: up to its mark, or between the added year and the mark it resumes at. | `syncRun.retryFailedChunk` |
| `scanSync` | Reads one `syncs` row into a `Sync`. | `GetSyncs` |
| `syncRun.activityChunk` | Stores the activities of chunk and deletes the stored ones in chunk that Garmin no longer has. | `newSyncRun` |
| `syncRun.chunkAfterMark` | Returns the chunk that follows phase's mark, or false when the mark has reached today. | `syncRun.nextPhaseChunk` |
| `syncRun.chunkPhase` | First retries the phase's failed chunks that lie in days already done, then fetches chunks from the day after its mark to today, saving the mark after each. | `syncRun.pass` |
| `syncRun.complete` | Reports whether every phase reached today. | `Worker.ranToEnd` |
| `syncRun.deleteSplitFailures` | Forgets the failed split fetches of the runs ids. | `syncRun.activityChunk` |
| `syncRun.endFetchedExtension` | Sends phase back to where it was once the added year is fetched. | `syncRun.nextPhaseChunk` |
| `syncRun.extend` | Moves the backfill start 12 months back. | `syncRun.start` |
| `syncRun.failed` | Handles a failed Garmin request for item. | `syncRun.activityChunk`, `syncRun.healthChunk`, `syncRun.runSplits` |
| `syncRun.fetchChunk` | Fetches each item of phase for chunk that this sync hasn't attempted yet, so a pass resumed after a throttle doesn't fetch them again. | `syncRun.nextPhaseChunk` |
| `syncRun.fetchItem` | Fetches item unless this sync already attempted it. | `syncRun.catchUpChunk`, `syncRun.fetchChunk`, `syncRun.retryFailedChunk` |
| `syncRun.firstDay` | Returns the day after mark, or the backfill start if mark is "". | `syncRun.chunkAfterMark`, `syncRun.setWindow` |
| `syncRun.limit` | Returns the last day a chunk of phase may cover: today, or the end of the added year while an extension is pending. | `syncRun.chunkAfterMark`, `syncRun.retryFailedChunk` |
| `syncRun.markSynced` | Saves a complete sync's start, the basis of the next window (the phases fetched up to its day, however long the sync took), and its end, shown on the Data page. | `Worker.ranToEnd` |
| `syncRun.moveMarksToWindow` | Moves each phase's mark, and the mark a pending extension resumes at, back to the day before the sync window. | `syncRun.start` |
| `syncRun.nextPhaseChunk` | Fetches the chunk after phase's mark and saves the new mark. | `syncRun.chunkPhase` |
| `syncRun.pass` | Runs the phases in order. | `Worker.sync` |
| `syncRun.retryDone` | Retries, once per sync, the failed chunks of phase that its mark has already passed: ones skipped after too many attempts and then given another go by Refresh, or ones a differently aligned chunk has since covered. | `syncRun.chunkPhase` |
| `syncRun.retryFailedChunk` | Fetches the failed chunk item again if phase has passed its day and this sync hasn't attempted it yet. | `syncRun.retryDone` |
| `syncRun.start` | Loads the progress and sets the phases' starting points: the saved backfill progress, moved back to the sync window once a sync has completed. | `Worker.startRun` |

### `synclog_queries.go`

| Function | What it does | Called by |
|---|---|---|
| `DeleteFailure` | Forgets item's failures, after it succeeds. | `syncRun.activityChunk`, `syncRun.deleteSplitFailures`, `syncRun.healthChunk`, `syncRun.runSplits` |
| `DeleteFailures` | Forgets every failed item starting with prefix, skipped or not, and returns the earliest of them ("" if none). | `syncRun.refuse` |
| `GetGivenUpSplits` | Returns the runs whose splits failed MaxAttempts times, so the splits phase can skip them. | `syncRun.splits` |
| `GetRetryableItems` | Returns the failed items starting with prefix that have fewer than MaxAttempts attempts, in order. | `syncRun.retryDone` |
| `GetSkippedItemCount` | Returns how many items reached MaxAttempts. | `Worker.updateSkipped` |
| `RecordFailure` | Counts one more failed attempt at item, keeping the latest reason, and returns the attempts so far. | `syncRun.recordFailure` |

### `syncs_queries.go`

| Function | What it does | Called by |
|---|---|---|
| `FinishSync` | Closes sync id with end and sets its duration from its start, unless end.DurationUnknown. | `Worker.closeSync` |
| `GetLastSync` | Returns the newest sync row, or the zero Sync when there is none. | `Worker.Status` |
| `GetOpenSyncs` | Returns the ids of syncs that never ended, oldest first. | `Worker.closeCrashedSyncs` |
| `GetSyncs` | Returns up to limit syncs, newest first. | **nothing outside tests** |
| `StartSync` | Opens a sync row started at at and returns its id. | `Worker.recordStart` |

### `window.go`

| Function | What it does | Called by |
|---|---|---|
| `addDays` | Returns day plus count days. | `nextChunk`, `span.request`, `syncRun.catchUpChunk`, `syncRun.extend`, `syncRun.firstDay`, `syncRun.moveMarksToWindow`, `windowStart` |
| `dayOf` | Returns the calendar day of moment in location. | `syncRun.start`, `windowStart` |
| `earlierMark` | Returns whichever "done to" mark is earlier; "" (not started) is the earliest. | `syncRun.moveMarksToWindow` |
| `formatDay` | Formats a day as YYYY-MM-DD. | `syncRun.activityChunk`, `syncRun.catchUpChunk`, `syncRun.extend`, `syncRun.fetchChunk`, `syncRun.healthChunk`, `syncRun.moveMarksToWindow`, `syncRun.nextPhaseChunk`, `syncRun.refuse`, `syncRun.setWindow`, `syncRun.start` |
| `nextChunk` | Returns the chunk of at most chunkDays starting on from and ending no later than today. | `syncRun.catchUpChunk`, `syncRun.chunkAfterMark`, `syncRun.retryFailedChunk` |
| `parseDay` | Reads a YYYY-MM-DD day. | `syncRun.catchUp`, `syncRun.extend`, `syncRun.firstDay`, `syncRun.limit`, `syncRun.retryFailedChunk` |
| `span.request` | Is the range asked of Garmin for chunk: one extra day at each end, to absorb time zone edge cases. | `syncRun.activityChunk`, `syncRun.healthChunk` |
| `syncRun.setWindow` | Sets the days the run fetches: from the earlier phase's first day to today. | `syncRun.start` |
| `windowStart` | Returns the first day of the sync window: minWindowDays before today, or the day of the last successful sync if that is earlier. | `syncRun.moveMarksToWindow` |

### `worker.go`

| Function | What it does | Called by |
|---|---|---|
| `New` | Returns a worker that syncs garmin into database, with "today" and the sync window in location. | `Start` |
| `Worker.FetchAnotherYear` | Extends the history 12 months further back and asks for a sync that fetches it. | `Feature.fetchYear` |
| `Worker.Run` | Closes the syncs a crash left open, syncs straight away (which starts or resumes the backfill), then once per accepted Sync, until ctx ends. | `Start` |
| `Worker.Status` | Returns the worker's current state. | `Feature.Status`, `Feature.syncStatus` |
| `Worker.Stop` | Ends the running sync, if any; its progress so far is kept. | `Feature.stopSync` |
| `Worker.Sync` | Asks for a sync, recorded with trigger (one of the Trigger constants). | `Feature.sync` |
| `Worker.askLocked` | Asks for a sync with trigger if the state allows one and none is asked for yet, and reports whether it did. | `Worker.FetchAnotherYear`, `Worker.Sync` |
| `Worker.beginSync` | Takes the pending request, marks the worker as syncing and returns the context that Stop ends and the state from before. | `Worker.sync` |
| `Worker.canSyncLocked` | Reports whether the state allows a new sync request. | `Worker.FetchAnotherYear`, `Worker.askLocked` |
| `Worker.endSync` | Releases the running sync's context. | `Worker.sync` |
| `Worker.finish` | Records how the sync ended and reports whether to keep going. | `Worker.sync` |
| `Worker.keepRequest` | Keeps what a sync that didn't run was asked to do for the next one. | `Worker.recordStart`, `Worker.startRun` |
| `Worker.loadRefused` | Shows the types Garmin refused before the restart as unavailable, while the first sync asks for each of them once more. | `Worker.Run` |
| `Worker.logUnlessStopped` | Logs err as an error, unless ctx has ended: then the server is stopping and the failure is expected. | `Worker.closeCrashedSyncs`, `Worker.loadRefused`, `Worker.recordStart` |
| `Worker.markAvailable` | Removes healthType from the types Garmin refuses. | `syncRun.healthChunk` |
| `Worker.markUnavailable` | Records that Garmin refuses to provide healthType. | `syncRun.refuse` |
| `Worker.outcome` | Returns the state and the syncs row that the run's end err leads to. | `Worker.finish` |
| `Worker.ranToEnd` | Saves a sync that went through every phase as synced when it reached today, and returns the state and syncs row: done when nothing was left for the next sync. | `Worker.outcome` |
| `Worker.setLastSyncAt` | Stores when the last sync ended, for `Status` (under the mutex). | `syncRun.markSynced`, `syncRun.start` |
| `Worker.setState` | Stores the worker state and retry time, for `Status` (under the mutex). | `Worker.finish`, `Worker.sync`, `Worker.waitOutThrottle` |
| `Worker.startRun` | Starts run. | `Worker.sync` |
| `Worker.sync` | Runs one sync, recorded with trigger, to its end, waiting out throttles. | `Worker.Run` |
| `Worker.throttleEnd` | Returns the retry time while the worker is throttled, else zero. | `Worker.finish` |
| `Worker.updateSkipped` | Refreshes the skipped item count shown by Status. | `Worker.finish` |
| `Worker.waitOutThrottle` | Waits throttleWait, or until ctx ends. | `Worker.sync` |
