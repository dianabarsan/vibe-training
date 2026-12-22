# Stored FIT files: design (2026-12-22)

**Status:** approved by the owner (2026-12-22). The decisions come from the owner, in the brainstorm record `docs/designs/2026-12-19-stored-fit-files-findings.md` and in the answers below. Sketches still marked "not decided" are settled only once the owner approves this design.

## Why

Garmin removed the activity details endpoint (`/activity-service/activity/{id}/details` returns 404 for every activity), so runs no longer get splits. The sync skips splits for now (`fbc5d5f`). The activity file download (`/download-service/files/activity/{id}`) still works. It returns a ZIP holding the run's FIT file, with per-second heart rate, speed, distance, cadence, altitude and power (`docs/designs/2026-12-18-fit-download-findings.md`).

The download is expensive, so a run's file is downloaded once and kept. Splits are computed from the stored file. If the splits ever need computing another way, or another export needs the per-second data, the stored file is read again and Garmin is not asked twice.

## Goals

- New runs get their FIT file downloaded once, stored, and parsed into splits.
- The stored file is the source for any later computation, so no second download is needed.
- Splits keep their current stored format. The 186 runs that already have splits stay valid.

## Non-goals

- No changes in garmin-training (the `garmin-connect` library or `garmin-mcp`).
- No files for runs already stored (189 today).
- No files for activities that are not runs.
- No new computations from the file in this stage (laps, Garmin's own splits, per-second series in the UI or the tools). The file is stored so they can come later.
- No Postgres support: see "Postgres" below.

## Decided (owner)

1. **No library changes.** vibe-training calls the existing `garmin-connect` `DownloadActivity(ctx, id, w)` instead of `ActivitySeries`. It stores the file, parses it itself with `github.com/muktihari/fit` (v0.28.8, evaluated in `docs/designs/2026-12-19-muktihari-fit-evaluation.md`), and computes and stores the splits itself.
2. **Splits keep their current format** (the `splits` table and `activities.Split`), so the stored splits stay compatible.
3. **Runs only:** the run types, as today (`activities.IsRun`: running, trail running, treadmill running, …). The per-second heart rate and speed are what's wanted, not only GPS.
4. **Stored as blobs in the database, zipped** as Garmin sends them. A file is unzipped only to parse it.
5. **Download once.** A new run's file is downloaded once.
6. **Edited runs:** a run that counts as changed under today's rule (`hasActivityChanged`: distance, duration or type) gets its file downloaded again and its splits computed again. This includes runs stored before this stage. The new file replaces the stored one.
7. **Deleted runs:** when a catch-up deletes a run Garmin no longer lists, its stored file stays.
8. **No files for runs already stored** when this stage ships.
9. **Fetch history** over a range never stored before (before 2025-12-04 today) stores those runs as new, so they get their files.
10. **Full refresh of one run:** a new route, triggered by hand from the UI (for example for the 3 stored runs with no splits: 2026-12-16, 2026-12-18 and 2026-12-19). It calls the activity list (`/activitylist-service/activities/search/activities`) for the run's day, instead of get activity (owner, 2026-12-22), and the FIT file download. If the run isn't in the list for its day any more, the refresh deletes it, as a catch-up does (its stored file stays, decision 7), and downloads nothing (owner, 2026-12-22). When the worker can't take it, the route answers like the syncer's fetch history route (owner, 2026-12-22: "just like syncer does"): throttled 409 `throttled`, key rejected 401 `key_rejected`, refused 403 `permissions_error`, no Garmin key 401 `not_connected`, body `{"error", "code"}`. An id that isn't a stored run gets 400 `{"error": "bad activity id", "code": "bad_activity_id"}`, as a bad date gets 400 `bad_date` (Claude's call, in the decision log). Then it parses the file and overwrites the stored activity, file and splits.
11. **Rules stay as they are** unless the owner explicitly changes them.

12. **Refresh goes through the syncer** (2026-12-22). Refresh requests wait in the worker's queue in memory. They are not persisted, so a restart loses them. Several refresh requests can wait at once (the queue today holds one request).

## Postgres

SQLite stores the file in a `BLOB` column, and Postgres needs `BYTEA`. A move to Postgres needs a migration for this column, as it already does for `documents.embedding`. This is noted in `docs/future-issues.md`.

## Size

The past year had 189 runs over 175 hours. Scaled from the 2026-12-16 run (147 KB zipped for 1 hour), that is about 25 MB a year. The database is 6.8 MB today.

## How it fits (sketch, not decided)

```
syncer.fetchActivities ──▶ activities.Upsert / ReplaceBetween   (returns new or changed ids, as today)
        │
        └─ for each new or changed run ──▶ activities.FetchFile(garmin, id)
                                              ├─ garmin.DownloadActivity → zipped bytes
                                              ├─ store the bytes (new table)
                                              └─ unzip → muktihari/fit → splits → activities.ReplaceSplits

POST refresh route ──▶ garmin Activities(run's day) → pick the run by id → store activity
                   └─▶ the same FetchFile(garmin, id)
```

- `internal/activities` owns the file table, the parsing and the splits, as it owns `activities` and `splits` today. `internal/syncer` only calls it.
- `garminconnector.Garmin` gets `DownloadActivity` in place of `Series` (it exists in the library already); the refresh uses the existing `Activities`.

## Questions and answers

All answered by the owner on 2026-12-22.

### 1. Computing the splits

The stored splits must keep their format and their meaning. Today they come from the library's `ActivitySeries.Splits(1000)`. It sums timer time (pauses left out) per kilometre, averages heart rate and cadence, and has a 1 m dead band for elevation. The FIT file gives timestamped records plus timer start and stop events. The ways to compute them:

- **A. Reuse the library's algorithm.** Build a `garminconnect.ActivitySeries` from the FIT records and call `.Splits(1000)`. `Points` and `SeriesPoint` are exported. Same code, so the same results as the 186 stored runs. vibe-training has to work out each point's timer duration from the start and stop events, and double the FIT cadence (it is per foot), to match the old meaning. It keeps a dependency on library code meant for the removed endpoint.
- **B. Write our own split code** in `internal/activities` from the FIT records. Full control, but it has to match the old results by hand, and it's a second copy of the same algorithm.
- **C. Use the watch's own split messages** from the FIT file. No computing, but they are Garmin's run/walk and workout splits (`rwd_run`, `interval_warmup`), not per-kilometre splits, so the meaning changes.

**Answer:** 
We go with C instead of per-kilometer automated splits. for interval runs, our splits will show actually relevant information, not mixed per-km rest pace + interval pace./ 

**What the 2026-12-16 file holds (Claude, 2026-12-22):**

- **48 split messages.** 9 are workout steps: `interval_warmup` (1678.7 m, 600 s), 4 × `interval_active` (one is 1667.2 m, 480 s), 3 × `interval_recovery` (one is 307.1 m, 120 s), and 1 × `interval_cooldown`. The other 39 are run/walk/stand detection: 12 × `rwd_run`, 14 × `rwd_walk` and 13 × `rwd_stand`, some only metres long and some with no distance.
- **16 laps:** the watch's own laps inside each step. They are 1 km by distance, then the rest of the step by time (for example warmup 1000.0 m + 678.8 m), and each carries its intensity (warmup, interval, recovery, cooldown).

**Owner's rule (2026-12-22):** a workout step under 1 km becomes one split. A longer step is cut into 1 km splits plus the rest (2.5 km: 1 + 1 + 0.5), each with its own averages. The owner asked whether this matches Garmin's laps.

**Check against the 2026-12-16 file (Claude, 2026-12-22):** yes. Each of the 9 steps equals its laps added together: warmup 1678.7 m = 1000.0 + 678.8; intervals 1000 + 667.2 / 663.2 / 684.2 / 665.5; each recovery (307.1, 268.6, 253.8 m) is a single lap; cooldown 2067.8 m = 1000.0 + 664.4 + 403.5. The laps come from the watch, so they follow its settings: 1 km auto-lap here, and a press of the lap button would cut a lap too. A run with no workout has only the 1 km auto-laps, which is the old per-kilometre split.

**Decided (owner, 2026-12-22):** a new run's stored splits are the watch's laps from its FIT file, one split per lap, in the current `splits` format. For a run with no workout these are the 1 km auto-laps, so they mean the same as the old per-kilometre splits. A workout run gets its steps cut as above, which the old splits didn't do.

**Decided (owner, 2026-12-22, stage review round 4, §8):** a lap over 1000 m is cut into its kilometres (1.6 km = 1 km + 0.6 km, 2 splits), each piece computed from the file's per-second records:

- A piece runs from its first record (included) to the next piece's first record (excluded). A piece holding only one record (one second) at the end of a lap is not made, so a lap ending at exactly 1000 m doesn't get a 1-second piece (Claude's call: its metres and second go to the piece before). A piece reaching 999 m counts as a full kilometre.
- Paused time (timer stopped) is left out of a piece's time, like a lap's timer time.
- Average HR is the mean of the records' HR, the way Garmin computes a lap's (checked on all 16 laps of the 2026-12-16 file).
- Climb uses the method that came closest to Garmin's laps (Garmin's own can't be matched): each altitude averaged with the 5 records either side, then rises of 1 m or more above the lowest point since the last counted rise.
- A lap of 1000 m or less keeps the watch's own totals. A lap whose records can't be used (none, or no distance) is kept as the watch's lap, with no computing.
- Runs already stored keep their splits.
- Garmin's data is not assumed corrupted (owner): no guard for a record distance that goes backwards.

**Decided (owner, 2026-12-22, stage review round 5, §10):** an activity that is no longer a run loses its stored file and splits, in a sync and in a refresh. Sync and refresh use the same code and behave the same: a refresh syncs its run's day (supersedes the earlier "a failed download replaces the stored file"). The selected run's file is always downloaded again: the button is there to fix old runs, only the ones the owner selects.

**Decided (owner, 2026-12-22, stage review round 7, §14):** the stored file and the splits stay in sync; no file means no splits. A failed download that keeps a stored file keeps its splits (read again from the file).

**Decided (owner, 2026-12-22, stage review round 8, §17):** when a download fails and the stored file can no longer be read (a stricter reader or a newer FIT library), the file is overwritten with NULL and its splits are removed, the same as having no file.
- `partial` is removed (table, `/api/data`, Data page, tool). The model sees each split as `lap` 1, 2, 3… with its distance always shown. The Data page's labels change later.

if a workout step is less than 1km, it becomes a split. if a workout step is more than 1km, each km becomes a split (if step has 2.5km, there are 3 splits, 1 + 1 + 0.5 each with their computed averages). does this match the garmin "laps"? 

### 2. The file table

Sketch, accepted by the owner ("activity_files is ok"):

```sql
CREATE TABLE activity_files (
    activity_id   BIGINT PRIMARY KEY,   -- no REFERENCES: the file stays when the run is deleted
    file          BLOB NOT NULL,        -- the ZIP as Garmin sent it
    downloaded_at TEXT NOT NULL         -- fixed-width time text, as elsewhere
);
```

What should the table be called, and which columns should it have?

**Answer:** activity_files is ok 

### 3. A failed download

Today's rule (syncer design, owner 2026-12-18): "a stored run with no splits yet gets its splits fetched again, even when unchanged", so a failed splits request is retried by the next sync. Decision 8 (no files for runs already stored) and decision 10 (missed runs are refreshed by hand) both point the other way. If a new run's download fails (a 429, say), should the next sync download it again, or does it wait for a manual refresh?

**Answer:** yes, syncer preserves the behavior and downloads missing files. 

**Later (owner, 2026-12-22, stage review):** `activity_files.file` is nullable. When Garmin rejects the download, the sync stores a row with `file = NULL` and logs the error, so the run isn't downloaded again and can be investigated. A throttle, a rejected key or a denied access is not a rejection (the run is downloaded again later); every other failed download is. A manual refresh whose download is rejected replaces a stored file with NULL (the owner takes that risk). The downloaded file is limited to 32 MiB (owner); a larger one is a rejection.

### 4. A file that can't be parsed

The ZIP downloads, but the FIT file inside it is broken or isn't an activity. Is the file still stored? Is the run marked as having no splits, and is an error row written?

Still open after the answer: a run with a good file and no splits looks the same as one whose file failed to parse. Is the failure recorded somewhere too (an `errors` row?)

**Answer (2026-12-22):** yes, in the `errors` table (it exists, migration 5), like the sync's other failures: `type` `sync`, `link_id` the sync id, and the detail carrying the run's activity id again, as it did for splits failures before splits were skipped. Code (sketch, not decided): `parse_failed`.

**Answer:** we store the broken file, for inspection, but the run has no splits. so we know the parsing failed. 

**Superseded (owner, 2026-12-22, stage review round 5, §9):** a file that can't be read (including laps out of time order) is handled as if Garmin returned 400: the error is logged (`parse_failed`), the run gets no splits, and the file row is NULL; a sync re-downloading an edited run keeps the old file.

### 5. A run with no distance

Today a run with no distance (`ErrNoDistance`, for example a treadmill run with no foot pod) is marked `no_splits` and isn't asked again. Is its file still downloaded and stored?

**Answer:** there are no runs without distance. it's a fabricated error. these files are not downloaded or stored. 

### 6. The refresh route

- Path and method (sketch, not decided: `POST /api/data/activities/{id}/refresh`).
- Does it go through the sync worker's queue, so it never calls Garmin at the same time as a sync? Or does it run on its own?
- Answers when Garmin throttles (429) or refuses (401, 403), and when the id isn't a stored run.
- The `raw` column today holds the activity's JSON from the activity list. `ActivityDetail` comes from another endpoint with another shape. What is stored in `raw` after a refresh?

**Answer:** we do it the simplest way possible. ideally, the activity feature is already decoupled enough from the syncer that we do not need the syncer at all for the calls. 
how complicated would it be to go through syncer?

**Owner (2026-12-22):** after a refresh, `raw` holds nothing. **Replaced (owner, 2026-12-22):** the refresh calls the activity list for the run's day instead of get activity, so `raw` keeps the list item, as for every other run (comparison in `docs/designs/2026-12-22-raw-vs-get-activity.md`).

Risk (resolved by calling the list): `list_activities` and `get_activity` decode `raw` as JSON for every run (`llmtools.DecodeRecord`, `internal/activities/activities_tools.go:195` and `:238`). An empty `raw` fails to decode, so `get_activity` errors for that run and `list_activities` errors for any range that holds it. Fields only `raw` has (training effect, for example) would be gone too.

**Claude's reply (2026-12-22):**

- **Through the syncer:** about the size of fetch history, so roughly 100 to 150 lines plus tests. That means a third kind of request in the worker's queue (`request` gets a `refresh` field next to `history`), a branch in `Worker.run`, refusal checks like `refuseHistoryLocked` (busy, throttled, key rejected, refused), and the route sits in `internal/syncer` instead of `internal/activities`. What it buys: Garmin is never called by two things at once, and a refresh respects the throttle wait and the stop-until-restart states.
- **Without the syncer:** the route sits in `internal/activities` and calls Garmin itself, with no change to `internal/syncer`. What it costs:
  - A refresh can run during a sync. Both call Garmin at once, so a 429 is more likely.
  - A refresh ignores the sync's throttle wait and its stopped state (rejected key, 403).
  - If the sync stores the same run at the same moment, the last writer wins. SQLite transactions keep the data whole, but one of the two writes is lost.

### 7. The refresh button on the Data page

Where does it go (for example, on each run in the activity list), and what does the page show while the refresh runs and when it fails?

**Answer:** it goes in the activity list, ui is still in design. the page shows nothing except a button now. 

### 8. Leftover splits code

`activities.FetchSplits`, `Series` in `garminconnector`, and the `ActivitySeries` calls lose their last user in vibe-training. `internal/garminsync` still calls them, but it isn't wired in and will be deleted. Delete them in this stage?

**Answer:** yes, delete them. 

## Risks

- **Privacy:** each file holds the run's GPS track and every heart-rate sample. It sits in the database and in every backup.
- **Rate limit:** each new or edited run costs one download on top of the list request. A long fetch history over old runs costs one download per run.
- **muktihari/fit is v0,** so its API may change between minor versions. It is pinned at v0.28.8. It adds about 4 MB to the binary.
- **Untested activity types:** only one outdoor run was probed. Treadmill and trail runs, very old runs and manual entries (which may have no file) are not checked.
- **Memory:** a hostile or huge file is parsed in memory. Only the library's fuzz test speaks to its bounds.

## Docs to update when built

README (Data page, splits, refresh), `docs/architecture-map.md` (new table, route, Garmin calls), CLAUDE.md layout line for `internal/activities`, and the syncer design's "Splits are not fetched for now" note.

**Later (owner, 2026-12-22, stage review):** while a run refresh runs, a sync asked for meanwhile is dropped and a fetch history is refused (`history_running`), as during a sync.
