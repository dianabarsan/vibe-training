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

# Round 4

`/code-review high` on `main..HEAD` after the round 3 changes. It found 1 important bug.

## 8. The model reads every lap as 1 km

**What happens now.** `get_activity` labels each split `"km": 1, 2, 3…` and adds `distance_km` only to a split under 1000 m. Splits are now the watch's laps, so a lap of 1000 m or more (a 1-mile auto-lap, a 2 km lap pressed by hand, a step cut by time) reaches the model with no distance: 1609 m in 8:02 reads as 1 km in 8:02. The Data page table has the same "Km" column.

**Answer (owner, 2026-12-22):** a lap over 1 km is cut into its kilometres: 1.6 km = 1 km + 0.6 km (2 splits).

**Answer (owner, 2026-12-22):** a lap only carries its totals, so each piece is computed from the file's per-second records, which we now read. (Measured on the 2026-12-16 run: 3,643 records; keeping time, distance, HR and altitude per record is 117 KB. At the 32 MiB limit it is about 11 MB.)

### Open questions

Please answer under each one.

1. **Where a piece ends.** Records are about a second (a few metres) apart, so there is rarely a record at exactly 1000 m into the lap. How is the point where one piece ends and the next starts chosen? 
A: inclusive start, exclusive end. but don't add a lap that has 1 second. so if last lap is at exactly 1000m, skip the last lap. laps of 999m count as 1km. 

2. **Pauses.** A lap's time today is its timer time, which leaves out pauses. When a pause falls inside a piece, how does it count in the piece's time? 
A: we ignore the pauses. 

3. **Average HR of a piece.** How is it computed from the records? (Records are not always one per second: with smart recording they can be several seconds apart.)
A: can we reverse engineer the way that garmin calculates avg hr? 

4. **Climb of a piece.** How is it computed from the records' altitude? (The lap's own climb comes from the watch's own filtering; adding up every rise between records gives a bigger number.)
A: can we reverse engineer the way that garmin calculates rise? 

5. **Laps of 1 km or less.** Do they keep the lap's own totals from the watch, or are they computed from the records like the pieces?
A: they keep lap's own totals. ideally we will have the same calculation. 

6. **Missing values.** Some records have no HR, no altitude or no distance (a dropped strap, a treadmill). What does a piece get then?
A: they do? have we seen one? 

7. **No records.** A file can have laps but no records, or records that don't cover a lap. What splits does that run get?
A: then we use the recorded laps and do no calculations. 

8. **Runs already stored.** Their splits were made from the laps alone. Are they made again from their stored files, and when?
A: no, they are left as they are. 

9. **Labels.** The model sees `"km": 1, 2, 3…` and the Data page a "Km" column. A split can now be the 0.6 km end of a lap followed by a new lap. How is each split labelled, and is its distance always shown?
update the tool. we will update the ui later. 

10. **Partial.** A split under 1000 m is marked `partial` today. Does that stay?
A: no, splits are not partial. 

### Findings for your answers (Claude, 2026-12-22)

Checked against the 2026-12-16 file, the only FIT file we have locally (16 laps, 3,643 records).

**3. Average HR.** Yes. Garmin's lap average HR is the plain mean of the records' HR inside the lap, rounded. It matched all 16 laps (for example 160.90 → 161, 148.71 → 149, 183.62 → 184). Records are 1 second apart in this file, and none are written while the timer is stopped, so the mean leaves pauses out on its own. A file recorded every few seconds (smart recording) wasn't available to check.

**4. Climb.** No exact match. The watch computes climb from its barometer before recording, at a finer step than the altitude stored in the records, and Garmin doesn't publish the method. Garmin's 16 laps total 43 m; adding every rise between records gives 70 m. I tried 25 variants (a minimum rise of 1–5 m before counting, smoothing over 2–30 s, and both together). The closest, averaging each altitude with the 5 records either side (11 records) and then counting rises of 1 m or more above the lowest point since the last counted rise, totals 46 m and is off by 7 m over the 16 laps (no lap off by more than 2 m). Not the same as Garmin's.

**6. Missing values.** Not seen: in this file all 3,643 records have HR, distance and altitude. It's the only file we have.

**Pauses (for 2).** The watch writes no records while the timer is stopped: this file has 11 gaps of 14–98 seconds, each at a timer stop.

**Partial (for 10).** `partial` is a column of the `splits` table, sent by `/api/data` to the Data page (shown as "3 (partial)") and to the model.

### Follow-up questions

Please answer under each one.

1b. **When a lap is cut.** Your answer: start inclusive, end exclusive; no piece of 1 second; a 999 m lap counts as 1 km. Please state the rule as a number: from what length does a lap get cut, and how short (in metres or seconds) can the last piece be before it's dropped or added to the piece before it?

A: a lap gets cut at 1000m. 

2b. **Pauses.** "We ignore the pauses": does a piece's time leave out the paused time (like the lap's timer time today), or count it (end time minus start time)?

A: we leave out the paused time. 

4b. **Climb.** Garmin's method can't be matched exactly (finding 4). How is a piece's climb computed?

A: use one of your methods that match the garmin laps closest. 

9b. **What the model sees.** For each split, what fields and label does `get_activity` give the model?

A: use lap terminology: lap 1, lap 2, and share distance for each one. 

10b. **Partial.** Is the `partial` column removed from the table, the `/api/data` answer and the Data page, or kept and always false? (Your rule "update the UI later" covers the Data page.)

yes, partial is removed. 

### After the fix

The per-task review of 1627bf8 found nothing at 80% confidence or more. Below that, it noted that a file whose record distance goes backwards across a kilometre line would give an extra tiny piece.

**Answer (owner, 2026-12-22):** we don't assume Garmin data is corrupted. No guard.

# Round 5

`/code-review high` on `main..HEAD` after the lap cutting (1627bf8, 4e07171). It found 3 important bugs. One is already answered (below); the other two need you. Per `docs/guidelines/review.md` they come to you; I made no change.

**Already answered.** Clicking Refresh doesn't update the open splits table or the activity list until the next real sync. This is round 1's §2: "the UI is not finalized, for now we just add a button. No need to handle refresh." Already in `docs/future-issues.md`.

## 9. Laps out of time order crash the server

**What happens now.** `ParseLaps` takes each lap's records from its start to the next lap's start. If a later lap starts before an earlier one (out of order, or a start time the file marks as invalid), the record range runs backwards and Go panics. Nothing recovers it in the sync worker, so the whole server exits. The file was already stored and the run has no splits, so the next start downloads it again and crashes again.

**The problem.** Your rule is that we don't assume Garmin data is corrupted. This case doesn't give wrong numbers; it stops the app, every time it starts, until the run is deleted by hand.

**Question:** When a file's laps are not in time order, what should happen?

**Answer (owner, 2026-12-22):** treat it as corrupted and log the error; set the row as if Garmin returned 400. Asked whether that covers every file we can't read (cut short, not an activity, too many laps), which kept the stored file until now: "yes, store as null." So any file that can't be read is handled like a rejected download: the error is logged (`parse_failed`), the run gets no splits, and the file row is NULL (a sync re-downloading an edited run keeps the old file, as for a 400).

## 10. A refresh of an activity that is no longer a run

**What happens now.** A refresh stores the activity as Garmin has it now, then always downloads its file and stores its splits. If you changed the run to another type in Garmin (say walking) and then click Refresh, the walk gets a stored file and splits. The design says files and splits are for runs only; the sync already skips non-runs.

**Question:** When a refresh finds the activity is no longer a run, what happens: to the download, and to the file and splits already stored for it?

**Answer (owner, 2026-12-22):** remove the file and the splits (and nothing is downloaded).

Asked whether the sync should do the same for a run changed to another type: "both sync and refresh activity should use the same code, and have same behavior." Asked whether that also covers the two differences (a refresh always downloads; a refresh's rejected or unreadable download replaces the stored file with NULL): "refresh behaves like sync." This supersedes round 2's §5 answer for the refresh.

Then asked whether a refresh should still download an old run's file (a sync never does, since the run has splits): "no, we are adding the refresh button specifically to fix old runs, but just the ones i select." The selected run is downloaded again; everything else is as in a sync.

# Round 6

`/code-review high` on `main..HEAD` after round 5 (ffc703e, cf763d0, 0151bcf, c228956). It found 4 important bugs. I checked each against the code. One is already answered by an earlier rule (below); the other three need you. I made no change.

**Already answered.** A refresh of an old run whose download fails with a 5xx, a timeout or an unreadable file deletes the run's old splits (`no_splits` is set). Round 1's §1 answer covers it: "a network throttle does not count as a reject, but anything else does. We won't make guesses." The run isn't lost for good: pressing Refresh again downloads it again.

## 11. Stop doesn't stop the waiting refreshes

**What happens now.** Pressing Stop ends the run in progress only. A stopped run ends as idle, and the waiting refreshes are dropped only after a run-ending error (throttle, rejected key, denied access). So after Stop, the next waiting refresh starts at once and calls Garmin again. Example: Refresh on 5 runs, then Stop during the first: refreshes 2 to 5 still run.

**Question:** What should Stop do to the refreshes still waiting?

**Answer (owner, 2026-12-22):** Stop removes the waiting refreshes too; "stop clears the queue".
Asked whether Stop also clears a sync or fetch history waiting in its own slot: "clear everything." Checked (Claude): nothing can wait there during a run. A sync asked for during a run is ignored (§7) and a fetch history is refused (`history_running`), so the refresh queue is all there is, and Stop clears it. No more code.

## 12. The last piece of a cut lap can be tiny or negative

**What happens now.** A cut lap's pieces are measured from the per-second records, and the last piece gets what is left of the watch's lap totals (Claude's call, so the pieces add up to the lap). On the 2026-12-16 file, the record distances run 1–3 m past the watch's own lap distances. So for a lap just over a whole number of kilometres (say 2000.5 m) whose records reach 2003 m, the first two pieces take about 2002 m and the last piece gets about −1.5 m and a negative or near-zero time. That split is stored and shown to the model and on the Data page.

**Question:** How should the last piece be made when the records and the watch's lap total disagree like this?

**Answer (owner, 2026-12-22):** keep the piece; let's see if that ever happens. Noted in `docs/future-issues.md` with a query to spot it.

## 13. A refresh deletes activities Garmin files under another day

**What happens now.** A refresh syncs its run's day as a catch-up of that one day (Claude's call when making a refresh behave like a sync). A catch-up deletes stored activities of the day that Garmin's list for the day leaves out. If Garmin files an activity under a different date than the app does (a run near midnight, or while travelling in another timezone), a refresh deletes it, and the selected run can be one of them. The refresh before this round had the same risk for the selected run only. Catch-ups over many days have it only at the edges of their range.

**Question:** Should a refresh delete stored activities its day's list leaves out, and if so which ones?

**Answer (owner, 2026-12-22):** too edge case; ignore timezone changes. No change: a refresh deletes what its day's list leaves out, like a catch-up.

# Round 7

`/code-review high` on `main..HEAD` after round 6 (585cd60). It found 2 important bugs. I checked both against the code; both need you. I made no change.

## 14. A failed refresh keeps the file but drops the splits

**What happens now.** A refresh always downloads the selected run again. If the download fails for any reason other than a throttle, a 401 or a 403 (a 5xx, a timeout, an unreadable file), the run is handled as rejected: a file already stored is kept (`MarkRejected`), but the splits are deleted and the run is marked `no_splits`. So a run with a good stored file and good splits ends up with the file and no splits. A sync re-downloading an edited run does the same. Pressing Refresh again downloads it again.

Round 6 covered the old runs (splits from before this stage, no file). This case is a run whose good file is still in the database.

**Question:** When a download fails and a good file is already stored, what happens to the run's splits?

**Answer (owner, 2026-12-22):** already covered: the stored file and the splits stay in sync. If we have no file we have no splits. So a failed download that keeps a stored file keeps its splits too; with no file stored, the run gets a NULL file row and no splits.

## 15. A throttled refresh leaves the app throttled after the retry time

**What happens now.** A refresh that Garmin throttles sets the worker to `throttled` with a retry time, like a sync (plan, Claude's call 5). A throttled sync is run again by the worker at the retry time, which moves the state on. A throttled refresh, like a throttled fetch history, isn't. So the state stays `throttled` after the retry time has passed, until the page's 15-minute timer asks for a sync. Meanwhile chat can't send (it waits while Garmin throttles), the status line says "retrying HH:MM" with a time already gone, and "Stop sync and use old data" does nothing (nothing is running). A throttled fetch history does the same today.

**Question:** What should the app do once a throttled refresh's retry time has passed?

**Answer (owner, 2026-12-22):** a UI question; we don't do UI now. No change. Noted in `docs/future-issues.md`.

# Round 8

`/code-review high` on `main..HEAD` after round 7 (c0df5c5). It found 3 important bugs. I checked each against the code.

**Already answered.** Record distances that go backwards inside a lap (999, 1001, 999, 1000.5) make an extra tiny or negative piece. Round 4's answer: we don't assume Garmin data is corrupted; no guard.

## 16. The file and the splits are written in two steps

**What happens now.** A download stores the file, then the splits, in two separate transactions; a rejection stores the NULL row, then clears the splits, the same way. A Stop or a database error between the two leaves the new file (or the NULL row) next to the old splits, and nothing repairs it later (the run has splits, so it isn't downloaded again). This breaks the owner's rule that the file and the splits stay in sync.

**Fixed (Claude, 2026-12-22):** the file row and the splits are written in one transaction.

## 17. A stored file that no longer parses is replaced with NULL

**What happens now.** When a download is rejected and a file is already stored, its splits are read from it again (§14). If that stored file can't be read, I treated it as no file (Claude's call in round 7): its bytes are overwritten with NULL and the run gets no splits. A stored file is always parsed before it is stored, so this only happens if the parser later gets stricter (a lower lap or record limit, a new check) or a file was stored by an earlier build of this branch. Then the only copy of that file is lost.

**Question:** When a rejected re-download finds a stored file that can no longer be read, what happens to that file?

**Answer (owner, 2026-12-22):** overwritten with NULL is fine. No code change.

# Round 9

`/code-review high` on `main..HEAD` after round 8 (0230dba). It found 4 bugs. Three were answered in earlier rounds; one needs you. I made no change.

**Already answered.**

- A sync asked for while a run refresh runs is dropped (also the app-open sync and the page timer's sync). The design's "Later (owner, stage review)" entry: a sync asked for during a refresh is dropped.
- A refresh deletes a run whose start was moved to another day on Garmin. §13's answer: a refresh deletes what its day's list leaves out, like a catch-up.
- Record distances that dip and recover across a kilometre mark make a tiny or negative piece. Round 4: no guard; §12: keep the piece and watch for it.

## 18. A multisport run's file may hold the other parts' laps

**What happens now.** The activity list asks Garmin for child activities too, so the running part of a multisport activity is stored as a run and its file is downloaded by the child's id. `ParseLaps` keeps every lap in the file and does not look at the sport or session a lap belongs to. If Garmin's download for a child id returns the whole multisport file, the bike, swim and transition laps become that run's splits (on the Data page and in `get_activity` with `full: true`).

Not checked: what Garmin returns for a child id. Your data has 4 multisport activities; none of their 8 parts is a run (strength, mobility, indoor cardio, cycling), so your data cannot show it today.

**Question:** What should happen to a run that is part of a multisport activity?

**Answer (owner, 2026-12-22):** add it to future issues. No change now.

# Round 10

`/code-review high` on `main..HEAD` after round 9 (9093bf3). It found 1 bug, already answered. I made no change.

**Already answered.** Record distances that dip and recover across a kilometre mark (990, 1001, 999, 1002 m) start the same kilometre twice, so a split of about 1 m is stored. Round 4: we don't assume Garmin data is corrupted, no guard; §12: keep the piece and watch for it (future issue "The last piece of a cut lap can be tiny or negative").
