# Stored FIT files: brainstorm record (2026-12-19)

Started by the owner after the FIT download findings (`2026-12-18-fit-download-findings.md`) and the choice of `github.com/muktihari/fit` (`2026-12-19-muktihari-fit-evaluation.md`).

## The owner's goal

- The activity file download is expensive. A run's file is never downloaded twice.
- The parsed result depends on the library's API and on how we compute things (splits, exports). A change there must not mean downloading the files again.
- So `garmin-connect` also hands back the FIT file itself, and the file is **stored** (kept for use, not archived), so later computations read the stored file and never ask Garmin again.

## Facts

- `garmin-connect` already has `DownloadActivity(ctx, id, w io.Writer)`: it streams the original file (a ZIP holding `<id>_ACTIVITY.fit`) to any writer. The bytes are already available to the caller; what is missing is reading a FIT file the caller already holds.
- Size: 147 KB zipped, 351 KB unzipped for one 1-hour run.

## Risks raised (not answered)

- **Database size:** the database is 6.8 MB today. A year of activities is 686 (165 runs); at about 150 KB zipped each that is about 100 MB a year (25 MB for runs only), several times more unzipped. Every backup copies all of it.

- **Storage size:** about 150 KB a run zipped; grows with every activity, forever. Where it lives decides backups and the Docker volume.
- **Privacy:** the files hold GPS positions and every heart-rate sample. They sit wherever the copy is kept and in every backup.
- **Edited activities:** unknown whether Garmin's file changes when an activity is edited in Garmin Connect (distance, type). If it does, "never download twice" and "up to date" conflict.
- **A file the library can't read:** keep it or not.

## Decided

- The files are stored as blobs in the database (owner, 2026-12-19; confirmed 2026-12-22 after the Postgres point). Moving to Postgres needs a migration from `BLOB` to `BYTEA`; noted in `docs/future-issues.md`.
- Only runs get their FIT file downloaded: `running`, `trail_running` and `treadmill_running`, because the point-by-point heart rate and speed are wanted, not just GPS (owner, 2026-12-19). Estimate for the past year's 189 runs (175 h), scaled from the 2026-12-16 run: about 25 MB zipped, about 61 MB unzipped.
- Files are stored zipped, as Garmin sends them; they are unzipped only to parse them (owner, 2026-12-19).
- A stored file stays when its run is deleted (a catch-up deletes runs Garmin no longer lists); "we keep the file for now" (owner, 2026-12-19). Follows from it, not decided: the files can't be deleted along with the `activities` row, so how they are tied to it is open for the data design.

## Open

- "We name the file so we can identify it and delete it" (owner, 2026-12-22): what the name is (a column in the blob's row that identifies its run?) is being clarified.

- Whether an edited run (changed in Garmin Connect) gets its file downloaded again.
