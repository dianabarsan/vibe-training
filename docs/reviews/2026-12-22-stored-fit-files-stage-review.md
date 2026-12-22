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

# Round 2

`/code-review high` on `f69e59f..HEAD` after the round 1 answers. It found 2 important bugs. Both follow from "anything but a throttle is a rejection". I made no change.

## 4. A rejected key or denied access marks the run as rejected

**What happens now.** If Garmin answers a file download with 401 (key rejected) or 403 (access denied), the run gets a NULL file row and no splits, and the sync stops. I read "anything else" literally (decision log).

**The problem.** That answer is about the account, not the file. After you fix the key, the run is never downloaded again unless it changes in Garmin Connect or you refresh it by hand.

**Question:** Does a rejected key or a denied access also count as Garmin rejecting the run's file?

**Answer (owner, 2026-12-22):** no, a rejected key doesn't count. (Claude's call: a denied access doesn't either; both are about the account.)

## 5. A failed download replaces a good stored file

**What happens now.** A rejected download stores NULL over whatever the run had. That happens when an edited run is downloaded again, and on every manual refresh.

**The problem.** If a run already has a good file and splits, and the new download fails (a 500, an empty answer, a file over 32 MiB), the stored file becomes NULL and the splits are deleted. The kept file is lost for good.

**Question:** When a run already has a stored file and its new download is rejected, what happens to the stored file and its splits?

**Answer (owner, 2026-12-22):** a manual refresh takes that risk: the file is replaced. (Claude's call: a sync re-downloading an edited run keeps the old file; the run gets no splits and isn't downloaded again until it changes.)

# Round 3

`/code-review high` on `f69e59f..HEAD` after the round 2 answers. It found 2 important bugs. This is the third round, so per `docs/guidelines/review.md` they come to you; I made no change.

## 6. A 401 from the download itself counts as a rejected file

**What happens now.** A rejected key is recognised only by the error the token exchange gives (`auth.ErrInvalidKey`). If the token works but the download answers 401 (the library's `garminconnect.ErrUnauthorized`), or getting the token fails for another reason (a network error), the download counts as a rejection: the run gets a NULL file row and is never downloaded again.

**The problem.** Your answer was that a rejected key is not a rejected file. A 401 on the download is the key or token being refused, not the file.

**Question:** Should a 401 on the download, and a failure to get a token, be treated like a rejected key (no NULL row, downloaded again later)?

**Answer (owner, 2026-12-22):** any 401 is a rejected key, always, in any request. If that needs a middleware in our HTTP request module, add it. Done in the syncer's `classify` (the only Garmin caller today); the middleware is a note in `docs/future-issues.md`. A token failure that isn't a 401 (a network error) is still a rejected file.

## 7. A sync asked for during a run refresh is dropped

**What happens now.** A refresh runs with the worker in the "syncing" state. A sync asked for meanwhile (the 15-minute timer, opening the app, a new chat) is ignored, and a fetch history is refused with `history_running`. This is how a sync asked for during another sync has always behaved; the refresh now has the same effect.

**The problem.** Round 1's rule "a sync or fetch history already asked for runs before waiting refreshes" can't happen while a refresh runs: nothing is queued then. The data waits for the next timer tick or app open.

**Question:** While a run refresh runs, should a sync or fetch history asked for meanwhile wait and run after it, or be dropped as during a sync?

**Answer (owner, 2026-12-22):** dropped. No change.
