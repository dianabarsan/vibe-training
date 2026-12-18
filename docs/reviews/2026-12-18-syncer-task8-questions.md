# Syncer Task 8 (data page): open questions

The Task 8 review raised three points about how the data page behaves. Each is a choice about the page, so it is the owner's call. Answer under each question.

## 1. The activity list after a sync that partly failed

The activity list, and an open run's splits, reload when the status's `lastSyncAt` changes. `lastSyncAt` is the end of the last sync in which every type succeeded (`getLastSync` in `internal/syncer/log_queries.go`).

- A sync that stores new activities but has one failed type (say sleep) does not move `lastSyncAt`, so the new activities don't show until a later sync fully succeeds or the page is reopened.
- The same goes for a fetch history in which one type fails. A fetch history in which every type succeeds does move it (its own run row ends done).
- Later syncs on the same day skip a type that failed three times, so they can succeed fully and move `lastSyncAt` again.

Before this change the list also reloaded when the stored activity count grew; that count is no longer in the status.

**Question:** when should the activity list reload?

Answer: we will figure this out when we design the UI. right now a reload is fine. 

## 2. The fetch history buttons while a run is going

"Refresh" is disabled while the state is `syncing` or `throttled`. "Fetch history" and "Resume fetch history" are not: pressing one during a run gets the server's 409 message (for example "a fetch history is already running"). A fetch history that starts shows nothing on the page, since the status panel is gone.

**Question:** should the fetch history buttons react to the sync state, and should the page show that a fetch history started?

Answer: yes, fetch history buttons should be disabled when a sync is running. the page should show that fetch history is running. 

## 3. A future date in the date input

The date input accepts any date. A date after today gets a 400 `bad date` from the server, and the page shows the general alert "Couldn't start the fetch history. Try again." (it doesn't show the server's text for a 400).

**Question:** what should happen when a date after today is picked?

Answer: the endpoint should validate that the date is in the past. 

## Follow-up questions

### 1a. What "a reload is fine" means

Today the list reloads when `lastSyncAt` changes and when the page is opened again. A browser reload also shows the new activities.

**Question:** does "a reload is fine" mean the page stays as it is now (the user reloads the page to see activities from a partly failed sync), or that the list should reload after every sync that ends, failed types or not?

Answer: page stays as it is (owner, 2026-12-18).

### 2a. Telling a fetch history from a normal sync

The status the page reads (`GET /api/data/sync-status`) has only `state`, `retryAt` and `lastSyncAt`. While a fetch history runs, `state` is `syncing`, the same as for a normal sync. So the page can't tell which one is running without a change on the server.

Also, "Refresh" is disabled while `syncing` and while `throttled` (the 5-minute wait after a throttle).

**Question:** should the page say "fetch history running" only for a fetch history (which needs the server to say which kind of run is going), or show one message for any run? And should the fetch history buttons also be disabled while `throttled`?

Answer: for now it's ok that it says syncing (owner, 2026-12-18).

### 3a. Today as the start date, and the message

The endpoint already answers 400 `bad date` for a date after today; today itself is accepted. "In the past" could mean today is refused too. The page shows the general alert for a 400, not the server's text.

**Question:** should today be refused as well? And should the page show the server's "bad date" text (or another message) instead of the general alert?

Answer: the server returns 400 and the page shows bad date. When the UI is designed, the date picker won't allow a future date; that comes later (owner, 2026-12-18).
