# Stored FIT files: stage review, round 1

`/code-review high` on the whole branch (`f69e59f..HEAD`), 2026-12-22. It found 3 important bugs and 1 small one.

**Fixed:** pressing a run's Refresh while the Garmin key was rejected or Garmin was not connected logged you out of the app. The route answers 401 with a code (`key_rejected`, `not_connected`), and the web client took every 401 for a lost session. Now a 401 that carries a code is only a refusal (commit "fix(web): a Garmin refusal of a run refresh doesn't end the session").

The three below need your answer. I made no change for them.

## 1. A run whose file can never be downloaded

**What happens now.** A failed download is recorded in the errors table as `failed` with the activity id. The run keeps no splits, so the next sync tries the download again (your decision: "a failed download is retried by the next sync"). A failed download also fails the activities type for that sync.

**The problem.** If Garmin always refuses one run's file, the same failure repeats on every sync whose range covers that run. Garmin may answer 404 or an empty answer for a run entered by hand with no watch file; we haven't checked this. A fetch history moves on month by month only when a month succeeds, so it stops at that run's month on every resume and never fetches the later months.

**Question:** What should happen to a run whose file download fails the same way every time?

**Answer (owner, 2026-12-22):** `activity_files.file` becomes nullable. When Garmin rejects the download, the sync stores a row with `file = NULL`; the error is logged, so it can be investigated.

Then (owner): a throttle doesn't count as a rejection; anything else does, no guessing.

## 2. The Data page doesn't show a refresh's result

**What happens now.** The activity list and an open run's splits reload only when the status's `lastSyncAt` changes. After the last review, a run refresh no longer counts as a sync, so `lastSyncAt` doesn't move when a refresh finishes. The Refresh button only asks for the status again, right after the server accepts the refresh, and the refresh is still running at that moment.

**The problem.** After a refresh:
- an open run still shows its old splits;
- a run the refresh deleted (Garmin no longer has it) stays in the list, and pressing its Refresh again answers 400.

Both last until the next real sync or until the page is opened again. A refresh takes about 2 Garmin calls, so it can start and end between two status polls (every 5 s when idle); the page may never see it running.

**Question:** How should the Data page learn that a refresh finished, so it shows the new splits and list?

**Answer (owner, 2026-12-22):** the UI is not final; for now it's only the button. No change: the page doesn't show a refresh's result.

## 3. No size limit on the downloaded zip (small)

**What happens now.** `FetchFile` reads Garmin's whole answer into memory and stores it as a BLOB. The 32 MiB limit applies only later, when the zip is opened to read the FIT file.

**The problem.** A broken or huge answer (from Garmin or anything between us and Garmin) would fill memory and be kept in the database for good. Real files are about 150 KB per hour of running.

**Question:** Do you want a size limit on the downloaded file, and if so, what limit?

**Answer (owner, 2026-12-22):** yes, 32 MiB. A larger file is a rejected download.
