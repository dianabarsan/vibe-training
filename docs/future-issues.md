# Future issues

Known problems we chose not to fix yet, each with what should make us look at
it again. Newest first.

## Postgres needs BYTEA where SQLite has BLOB (2026-12-22)

**Where:** `documents.embedding` (migration 10), and the stored FIT files (planned, `docs/designs/2026-12-19-stored-fit-files-findings.md`).

**What:** SQLite takes `BLOB`; Postgres has no `BLOB` type and needs `BYTEA`. Standard SQL has no type both accept, so these columns can't be written once for both databases.

**Why not fixed:** the app runs on SQLite only. The owner chose blobs in the database for the FIT files and accepts this (2026-12-22).

**When to look again:** when moving to Postgres. A required migration then changes every `BLOB` column to `BYTEA` and moves the data.

## Chat routes use a test-only service interface (2026-12-16)

**Where:** `chatService` in `internal/chats/feature.go`; the fake is
`fakeChat` in `internal/chats/routes_helpers_test.go`.

**What:** chat's `Feature` holds its service through the private
`chatService` interface (9 methods). The app always passes the real
`*Service`; the interface exists only so 22 route tests
(`routes_test.go`, `stream_routes_test.go`) can run over `fakeChat`, a
scripted fake of about 85 lines, without a model or a database. Tests reach
it through `NewFeatureWith` in `export_test.go`.

**Why not fixed:** the owner accepted it for now (2026-12-16); there is no
agreed design for testing the routes without it.

**Look again when:** `chatService` gains methods or `fakeChat` keeps growing,
or the route tests change to run over a real `Service`.

## Chat sets the error's link itself (2026-12-14)

**Where:** `AddErrorMessage` in chat's data file in `internal/chats`.

**What:** a failed tool call saves an error row and a message row in one
transaction, linked both ways. `errorlog.Add` writes the error row, but the
link back to the message (`errors.link_id`) is set by an `UPDATE` in chat's
own SQL, because the message id is only known after the error is saved.
`errorlog` owns the `errors` table, so this breaks the refactor rule "writes go
through the owner".

**Why not fixed:** no agreed design yet for setting the link through
`errorlog`.

**Look again when:** the `errors` table or its link changes, or another
feature needs to link an error to a row it saves.

## Chat writes the memory tables itself (2026-12-14)

**Where:** chat's data file in `internal/chats` (refactor plan question P2).

**What:** when the model calls `remember` or `forget`, chat saves the tool's
message row and the memory change in one transaction, so the memory keeps the
id of the message that made it (`memories.message_id`,
`memory_archive.replaced_by_message_id`). To keep that, the SQL that writes
`memories` and `memory_archive` lives in chat's data file, although
`memories` owns those tables. This breaks the refactor rule "writes go
through the owner".

**Why not fixed:** no good way yet to save another feature's change inside
chat's transaction and still keep the message id.

**Look again when:** the memory tables change, or a second feature needs to
write inside chat's transaction.

## Action lines need rethinking (2026-12-13)

**Where:** `internal/formatters/actionline.go` (moved there by the refactor,
Task 5).

**What:** an action line is the short text a page shows for a tool call
("checked your sleep"). Today one file knows the name of every tool. With
tools moving into each feature's `tools.go`, a shared `formatters/` package
would have to know every feature's tools.

**Why not fixed:** to be rethought as its own topic; not decided how yet.

**Look again when:** moving the tools into feature packages in the refactor.

## A piece can wait for the next signal after a round ends (2026-12-13)

**Where:** the embedding round in `internal/history` (refactor decision 9,
code in `docs/designs/2026-12-13-embedding-round-code.md`).

**What:** a round stops when the database returns 0 pending pieces, then
marks itself not running. A piece written in between, whose signal arrives
while the round still counts as running, has its signal skipped. It is
embedded on the next signal or server start.

**Why not fixed:** the window is milliseconds; accepted as a trade-off.

**Look again when:** a message or memory version shows up in search later
than expected, or chat traffic gets busy enough that it happens.

## One bad piece fails a whole embedding batch (2026-12-13)

**Where:** `internal/history/embedder.go`, `embedBatch` and `recordFailure`.

**What:** up to 100 pieces (`BatchSize`) go to the embeddings API in one call,
and the API fails the call as a whole: it has no per-input errors. Our own
checks on the response (vector count, index, empty vector) also fail the
whole batch. So one text the provider rejects fails all 100 pieces, they are
all retried together, and the `errors` row links only to the batch's first
piece.

**Why not fixed:** we don't know yet how batches fail in practice, so any fix
would be a guess. Decided in the refactor brainstorm
(`docs/designs/2026-12-13-refactor-findings.md`).

**Look again when:** the first `embedding` row shows up in the `errors` table.

**What to inspect then:** the row holds the code (`http_<status>`, `timeout`
or `failed`), the provider's response body in `detail`, the piece count, and
the first piece's id in `link_id`. Batches are read oldest first, so the
failed batch is that id and the next pending pieces up to the count.

## One activity that always fails blocks the activities catch-up (new sync flow)

**Problem:** in the new sync flow (`docs/designs/2026-12-18-garminsync-simplify-findings.md`), one failed splits request fails the whole activities batch. If one run's splits always fail, the activities catch-up never succeeds: its start never moves, its range grows each day, and after 3 failures a day activities stop syncing for the rest of that day.

**Why not fixed:** we don't know yet how Garmin fails, so any workaround would be a guess. Decided in the garminsync simplify brainstorm, 2026-12-18.

**Look again when:** the activities row in `sync_log_detail` fails on several days in a row, or the same activity shows up in `errors` more than once.

**What to inspect then:** the `sync` rows in `errors` linked to those syncs: which activity, the code and the message.

## Partial results when a Garmin range request fails (new sync flow)

**Problem:** the library splits a long range into several requests. When one fails, it returns the days fetched before it together with the error, but our code drops them (`health.toDays`, the garminconnector's `Activities`). In the new sync flow (`docs/designs/2026-12-18-garminsync-simplify-findings.md`) a fetch history checkpoint then can't move past a failed request.

**Why not fixed:** we have never seen what these endpoints return with an error, so any handling would be a guess. Decided in the garminsync simplify brainstorm, 2026-12-18.

**Look again when:** a `sync` row in `errors` comes from a range request (activities list, sleep, daily summary, HRV, VO2 max).

**What to inspect then:** the error's code and message, what the response held, and whether the days fetched before it were valid. Add handling for that error once its shape is known.

## Stopping a sync during the splits loop logs one error per run left (syncer)

**Problem:** when a sync is stopped while `internal/syncer` fetches splits, the loop goes on through the runs left. For each, the "does it need splits" database check fails at once with `context canceled`, and `failed` logs two lines (the failure, then the failed attempt to record it), tagged code `store` instead of a stop. No Garmin request is sent and no `errors` row is written; the returned error repeats `context canceled` once per run left.

**Why not fixed:** only log noise, no lost data or wasted requests. Owner's call, 2026-12-18.

**Look again when:** the log noise gets in the way, or stopped syncs need their own error code.

**What to inspect then:** the log lines of a stopped sync; a check of `ctx.Err()` at the top of the splits loop would end it.

## A sync request can queue one extra sync in two short windows (syncer)

**Problem:** in `internal/syncer`'s worker, (1) between taking a request and starting the sync the state is still `idle`, so a second `Sync` in that gap queues one more sync; (2) a `Sync` that lands after `RetryAt` but before the throttle wait's timer fires is queued and runs right after the `throttle_retry` sync. Each window lasts microseconds; the cost is one extra today-only sync. The first window also lets a `FetchHistory` call queue a fetch history behind the sync being taken; it then runs after that sync.

**Why not fixed:** no data is lost or wrong. Owner's call, 2026-12-18.

**Look again when:** `sync_log` shows two syncs back to back with no reason, or Garmin request counts matter.

**What to inspect then:** the triggers and start times of the back-to-back rows; setting the state to `syncing` when the request is taken would close the first window.

## A throttled fetch history leaves the app looking busy (syncer)

**Problem:** after Garmin throttles a fetch history, the state stays `throttled` with a past retry time until the next sync request (timer, app open, new chat), since nothing retries a fetch history by itself. The data page buttons and chat Send stay disabled, and chat says "retrying at HH:MM", for up to about 15 minutes.

**Why not fixed:** the UI is temporary and will be designed later. Owner's call, 2026-12-18 (`docs/reviews/2026-12-18-syncer-code-review.md`, finding 1).

**Look again when:** designing the sync UI.

**What to inspect then:** `Worker.Status` after a throttled fetch history, and how the page and chat read `throttled`.

## A second fetch history in the queue window writes an empty "done" sync (syncer)

**Problem:** in the microsecond gap between the worker taking a request and starting it, a second `FetchHistory` can be queued. The first run finishes and deletes the `fetch_history` rows; the second finds none and writes a `sync_log` row with no types that ends `done`, so chat's "data fresh" flag turns true.

**Why not fixed:** the gap is microseconds. Owner's call, 2026-12-18 (review finding 2).

**Look again when:** a `sync_log` row with trigger `fetch_history`, `catchup = false`, outcome `done` and no `sync_log_detail` rows shows up.

**What to inspect then:** the start times of the two fetch history requests; marking the worker busy when it takes a request, or skipping the run when `fetch_history` is empty, would close it.

## A throttle or a stop hides earlier real failures from the daily limit (syncer)

**Problem:** on a throttle or a stop, every failed type of that sync becomes `retry`, including types that failed for real earlier in the same sync, so they don't count toward the three-failures-a-day rule. A type that always fails before a later type gets throttled is tried on every sync all day.

**Why not fixed:** follows the owner's rule that a stop or throttle marks the failed rows retry. Owner's call, 2026-12-18 (review finding 3).

**Look again when:** one type fails with code `failed` in most syncs of a day, next to `throttled` rows.

**What to inspect then:** the `sync_log_detail` rows of those syncs and the `errors` codes per type.

## The Data page doesn't show a run refresh's result

After a run's Refresh, an open run keeps its old splits and a run the refresh deleted stays listed, until the next sync or until the page is opened again (the list and splits reload only when `lastSyncAt` changes, and a refresh doesn't count as a sync). The owner chose to keep only the button for now (2026-12-22). **Look again:** when the Data page UI is designed.

## A 401 from Garmin outside the syncer

The owner's rule (2026-12-22): any 401 from Garmin, in any request, is a rejected key. Today only `internal/syncer` calls Garmin, and its `classify` (`internal/syncer/failures.go`) maps both `auth.ErrInvalidKey` and `garminconnect.ErrUnauthorized` to `key_rejected`. **Look again:** when another package starts calling Garmin; then the rule moves into `internal/garminconnector` (a middleware on its HTTP client) so every caller gets it.

## The last piece of a cut lap can be tiny or negative

A lap over 1 km is cut into kilometres measured from the per-second records, and the last piece gets what is left of the watch's lap totals. The records run 1–3 m past the watch's lap distances (2026-12-16 file), so a lap just over a whole number of kilometres can end with a piece of a few metres, or a negative distance and time (`internal/activities/fit.go`, `cutLap`). The owner's call (2026-12-22): keep the piece and see if it ever happens. **Look again:** when a stored split has a distance under 10 m or a duration of 0 s or less: `SELECT activity_id, idx, distance_m, duration_s FROM splits WHERE distance_m < 10 OR duration_s <= 0`.

## The app stays throttled after a throttled refresh's retry time

A run refresh (or a fetch history) that Garmin throttles sets the state to `throttled` with a retry time, but unlike a sync it isn't run again by itself, so the state stays `throttled` after the retry time until the page's 15-minute timer asks for a sync. Meanwhile chat can't send, the status line shows a retry time already gone, and "Stop sync and use old data" does nothing. The owner's call (2026-12-22, stage review round 7, §15): a UI question, left for the UI work. **Look again:** when the Data page and chat UI are reworked.

## A multisport run's file may hold the other parts' laps

The activity list asks Garmin for child activities too (`IncludeChildren` in `internal/garminconnector/garmin.go`), so the running part of a multisport activity is stored as a run and its FIT file is downloaded by the child's id. `ParseLaps` (`internal/activities/fit.go`) keeps every lap in the file and does not look at a lap's sport or session. If Garmin returns the whole multisport file for a child id, the other parts' laps (bike, swim, transitions) become the run's splits. Not checked what Garmin returns; on 2026-12-22 the owner's data had 4 multisport activities and none of their parts was a run. The owner's call (2026-12-22, stage review round 9, §18): left for later. **Look again:** when a stored run is part of a multisport activity: `SELECT id, day FROM activities WHERE type_key LIKE '%running%' AND json_extract(raw, '$.parentId') IS NOT NULL`.
