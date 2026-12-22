# Request for garmin-training: activity series from the FIT file

**Superseded 2026-12-22:** no changes in garmin-training; vibe-training uses `DownloadActivity` and parses the FIT file itself (`docs/designs/2026-12-19-stored-fit-files-findings.md`).

Paste this into a Claude session in `~/projects/garmin-training`. Written 2026-12-19 in vibe-training.

---

## The problem

Garmin removed the activity details endpoint. `GET /activity-service/activity/{id}/details` now returns `404 {"error":"NOT_FOUND","status":404}` for every activity. That includes old runs whose details loaded fine on 2026-12-14. The activity summary (`/activity-service/activity/{id}`) still works.

So `Client.ActivitySeries` (`garmin-connect/series.go:133`) fails for every activity. That breaks:

- `ActivitySeries.Splits`, and with it vibe-training's splits. `internal/activities.FetchSplits` calls `garmin.Series(id)`, then `series.Splits(1000)`. vibe-training's sync has stopped asking for splits until this is fixed.
- The `garmin-mcp` tools `get_activity_series` and `get_activity_splits` (`cmd/garmin-mcp/internal/mcpserver/tools.go:382`, `:402`).

The endpoints Garmin still lists for activities are:

- `/activity-service/activity/activityTypes/simple`
- `/activity-service/activity/{activityId}`
- `/activity-service/activity/{activityId}/workouts`
- `/activitylist-service/activities/search/activities`
- `/download-service/files/activity/{activityId}` (download the activity file)
- `/wellnessactivity-service/activity/summary/range/{fromDate}/{untilDate}`

## What we found

Both docs are already in this repo's `docs/`:

- `2026-12-18-fit-download-findings.md`: `Client.DownloadActivity` (`/download-service/files/activity/{id}`) works with the owner's key. It returns a ZIP holding one file, `<id>_ACTIVITY.fit`. For the 2026-12-16 run that was 147 KB zipped and 351 KB unzipped. The FIT file has 3,643 per-second records (time, distance, heart rate, cadence, speed, altitude, power, GPS), the watch's 16 laps, 48 split messages and the session summary.
- `2026-12-19-muktihari-fit-evaluation.md`: `github.com/muktihari/fit` v0.28.8 decoded that file in 21 ms. It gives typed messages with scaled values that match Garmin's summary. Every broken copy (cut short or with a byte flipped) returned an error, and none panicked. It is BSD 3-Clause, the decoder has no outside dependencies, govulncheck is clean, and it has a fuzz test.

## Decided by the owner

- FIT files are read with `github.com/muktihari/fit` (2026-12-19). We don't write our own decoder.
- The FIT reading goes in the library, `garmin-connect`. The `garmin-mcp` server doesn't need to change for this (2026-12-19).
- vibe-training's sync and fetch history skip splits until the library has this (2026-12-18).

## Not decided: questions for the owner

Ask these one at a time, in a brainstorm:

1. **API shape.** Should `ActivitySeries(ctx, id)` keep its signature and read the FIT file behind it, so callers don't change? Or should there be a new method, with `ActivitySeries` removed? The old `Total` and `Downsampled` fields don't apply to a FIT file.
2. **Mapping fields.** `SeriesPoint` has Time, Duration (timer seconds, pauses excluded), Distance, HeartRate, Speed, Elevation, Cadence (total steps per minute) and Power. In FIT records, cadence is per foot (92 in the sample) plus a fractional part, so doubling it is needed to keep today's meaning. Timer duration has to come from the timer start and stop events. Records carry wall-clock time only.
3. **Laps and Garmin's own splits.** The FIT file has the watch's laps, which the API never gave before. Should the library return them? The split messages carry types like `rwd_run`, `rwd_walk` and `interval_warmup`. Those are Garmin's run/walk and workout splits, not per-km splits.
4. **GPS.** Should positions be returned, or dropped?
5. **The MCP tools.** Do `get_activity_series` and `get_activity_splits` pick up the change for free, or stay broken until later?
6. **Release.** A new tag (v0.2.0?) so vibe-training can upgrade. This repo's `go.work` points `v0.1.0` at the local copy.

## Not checked yet

- Activity types other than outdoor runs (strength, treadmill, walks), and very old activities.
- How downloads count against Garmin's rate limit. One download per activity replaces one details request.
- What the download returns for an activity with no file. Manual entries probably have none.
- Memory use on a hostile file.

## Risks

- `muktihari/fit` is still v0, so its API may change between minor versions. Pin the version.
- It adds about 52,000 lines of generated code to the build (about 4 MB in a binary).
- The sample FIT file holds the owner's GPS positions. Don't commit it as test data without asking. Make a small synthetic file, or one with positions removed.
