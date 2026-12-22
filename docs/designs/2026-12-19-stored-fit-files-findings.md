# Stored FIT files: brainstorm record (2026-12-19)

Started by the owner after the FIT download findings (`2026-12-18-fit-download-findings.md`) and the choice of `github.com/muktihari/fit` (`2026-12-19-muktihari-fit-evaluation.md`).

## The owner's goal

- The activity file download is expensive. A run's file is never downloaded twice.
- The parsed result depends on the library's API and on how we compute things (splits, exports). A change there must not mean downloading the files again.
- So `garmin-connect` also hands back the FIT file itself, and the file is **stored** (kept for use, not archived), so later computations read the stored file and never ask Garmin again.

## Facts

- garmin-training, checked 2026-12-22: nothing built yet. `ActivitySeries` (`garmin-connect/series.go:133`) still asks the removed `/details` endpoint; the FIT request docs sit uncommitted in its `docs/`. The request's question 1 sketched `ActivitySeries` reading the FIT file behind its signature: the library would download the file and keep only the parsed result, so the caller never gets the file and any later change means downloading again. That shape works against the owner's goal.

- `garmin-connect` already has `DownloadActivity(ctx, id, w io.Writer)`: it streams the original file (a ZIP holding `<id>_ACTIVITY.fit`) to any writer. The bytes are already available to the caller; what is missing is reading a FIT file the caller already holds.
- Size: 147 KB zipped, 351 KB unzipped for one 1-hour run.

## Risks raised (not answered)

- **Database size:** the database is 6.8 MB today. A year of activities is 686 (165 runs); at about 150 KB zipped each that is about 100 MB a year (25 MB for runs only), several times more unzipped. Every backup copies all of it.

- **Storage size:** about 150 KB a run zipped; grows with every activity, forever. Where it lives decides backups and the Docker volume.
- **Privacy:** the files hold GPS positions and every heart-rate sample. They sit wherever the copy is kept and in every backup.
- **A file the library can't read:** keep it or not.

## Decided

- Only runs get their FIT file downloaded: `running`, `trail_running` and `treadmill_running`, because the point-by-point heart rate and speed are wanted, not just GPS (owner, 2026-12-19). Estimate for the past year's 189 runs (175 h), scaled from the 2026-12-16 run: about 25 MB zipped, about 61 MB unzipped.
- Files are stored zipped, as Garmin sends them; they are unzipped only to parse them (owner, 2026-12-19).
- A stored file stays when its run is deleted (a catch-up deletes runs Garmin no longer lists); "we keep the file for now" (owner, 2026-12-19). Follows from it, not decided: the files can't be deleted along with the `activities` row, so how they are tied to it is open for the data design.
- The files are stored as blobs in the database (owner, 2026-12-19; confirmed 2026-12-22). No file names: the naming idea applied to files on disk and is dropped. Moving to Postgres needs a migration from `BLOB` to `BYTEA`; noted in `docs/future-issues.md`.
- An edited run (changed in Garmin Connect) gets its file downloaded again, already stored runs included, and its splits are computed again (owner, 2026-12-22): the one exception to "never download twice". Today an edit is noticed when the distance, duration or type changes (`hasActivityChanged` in `internal/activities`).
- The edited run's new file replaces the stored one (owner, 2026-12-22).
- Runs already stored (189 today, 186 with splits from the old details endpoint) don't get their files downloaded (owner, 2026-12-22).
- A new route lets the UI fully refresh one run; the owner triggers it by hand for runs that missed their splits, such as the three stored runs with none (2026-12-16, 2026-12-18, 2026-12-19) (owner, 2026-12-22).
- A fetch history over a range never stored before (before 2025-12-04) stores those runs as new, so they get their files (owner, 2026-12-22).
- **No changes in the library** (owner, 2026-12-22). vibe-training calls `DownloadActivity` instead of `ActivitySeries`, stores the zipped file, parses the FIT file itself (with `github.com/muktihari/fit`) and computes and stores the splits itself. The stored splits keep their current format, so the splits already stored stay valid.
- The edit rule is today's rule, unchanged (`hasActivityChanged`: distance, duration or type). Owner, 2026-12-22: rules stay as they are unless the owner explicitly says otherwise.
- **Fully refresh a run** calls both Garmin endpoints, the activity (`/activity-service/activity/{id}`) and the FIT file download, then parses and overwrites the stored activity, file and splits (owner, 2026-12-22).

## Open

Nothing.
