# Syncer Task 8 (data page): open questions

The Task 8 review raised three points about how the data page behaves. Each is a choice about the page, so it is the owner's call. Answer under each question.

## 1. The activity list after a sync that partly failed

The activity list, and an open run's splits, reload when the status's `lastSyncAt` changes. `lastSyncAt` is the end of the last sync in which every type succeeded (`getLastSync` in `internal/syncer/log_queries.go`).

- A sync that stores new activities but has one failed type (say sleep) does not move `lastSyncAt`, so the new activities don't show until a later sync fully succeeds or the page is reopened.
- The same goes for a fetch history in which one type fails. A fetch history in which every type succeeds does move it (its own run row ends done).
- Later syncs on the same day skip a type that failed three times, so they can succeed fully and move `lastSyncAt` again.

Before this change the list also reloaded when the stored activity count grew; that count is no longer in the status.

**Question:** when should the activity list reload?

Answer:

## 2. The fetch history buttons while a run is going

"Refresh" is disabled while the state is `syncing` or `throttled`. "Fetch history" and "Resume fetch history" are not: pressing one during a run gets the server's 409 message (for example "a fetch history is already running"). A fetch history that starts shows nothing on the page, since the status panel is gone.

**Question:** should the fetch history buttons react to the sync state, and should the page show that a fetch history started?

Answer:

## 3. A future date in the date input

The date input accepts any date. A date after today gets a 400 `bad date` from the server, and the page shows the general alert "Couldn't start the fetch history. Try again." (it doesn't show the server's text for a 400).

**Question:** what should happen when a date after today is picked?

Answer:
