# Syncer stage review: findings for the owner

`/code-review high` on the whole syncer stage (`1fe9b5a^..HEAD`) returned six findings. I checked each against the code; all six describe what the code really does. Findings 1–3 and 6 need a decision from you. Findings 4 and 5 follow decisions you already made; they are listed so you can confirm them or reopen them.

Write your answer under each **Answer:** line.

## 1. A throttled fetch history leaves the app looking busy

When Garmin throttles a fetch history, the worker sets the state to `throttled` with a retry time 5 minutes ahead, as for a sync. But nothing retries a fetch history by itself (your decision), so nothing moves the state on when the retry time passes. It stays `throttled` until the next sync request comes in: the app's 15-minute timer, opening the app, or a new chat.

Meanwhile the data page (Refresh and both fetch history buttons) and the chat's Send button treat `throttled` as busy, and the chat's sync line says "retrying at HH:MM" although no retry is coming.

Example: a fetch history gets a 429 at 10:00. Until about 10:15 the buttons and chat Send stay disabled and the chat says "retrying at 10:05".

**Question:** what should the state be, and what should the page and the chat show, after a fetch history is throttled and its retry time has passed?

**Answer:** we figure out the UI later; no change now (owner, 2026-12-18).

## 2. A second fetch history can slip in and mark the data fresh

You accepted earlier that, in a gap of microseconds between the worker taking a request and starting it, a second request can be queued. The review found a worse effect when both requests are fetch histories:

1. The second `FetchHistory` passes the "already running" check and rewrites the `fetch_history` rows.
2. The first run does the work and, when every type is done, deletes the rows.
3. The second run then finds no rows and writes a `sync_log` row with no types that ends `done`.
4. That row is now the newest sync, so chat's "data fresh" flag turns true, even if the last real sync failed.

The gap is microseconds, so a double click is unlikely to hit it, but two tabs or a script could.

**Question:** should this be fixed now, and if so, which part: the gap itself, the empty `done` row, or both?

**Answer:** fine as is; no change now (owner, 2026-12-18).

## 3. A throttle or a stop wipes out earlier real failures in the same sync

On a throttle or a stop, the sync marks every failed type of that sync as `retry`, including types that failed for real earlier in the same sync. Rows marked `retry` don't count toward the three-failures-a-day rule.

Example: in every catch-up, sleep fails with a Garmin 500, then activities get a 429. Each time, sleep's row becomes `retry`, so sleep never reaches three failures and is tried on every sync all day.

Your decisions were "when we press stop, we set all of the failed rows to retry" and "throttle → retry" (the design says "the type is marked retry"). The code applies both to every failed row.

**Question:** on a throttle or a stop, should a type that already failed for real earlier in that sync keep its real failure, or become `retry` as now?

**Answer:** fine as is: a throttle or a stop keeps marking every failed type retry (owner, 2026-12-18).

## 4. An existing database stops syncing after the upgrade (your earlier decision)

Migration 12 keeps the old `syncs` rows but gives them no catch-up flag and no per-type rows. So an upgraded install looks like a fresh one: every sync plans nothing until the user runs a fetch history. Nothing on the page says so, since the status panel is gone. The README says it ("you also need to fetch your history once before the sync runs again").

This follows your decisions: start fresh with an empty database (old one kept as a backup), and a fresh install does nothing until a fetch history runs.

**Question:** keep this as is?

**Answer:** yes, keep it: the owner wants to test the new fetch history (owner, 2026-12-18).

## 5. One request that always fails holds a type back for good (in future-issues)

If one run's splits request (or one health day) always fails, the whole type fails, so its catch-up point never moves. Every day the catch-up starts again from that old date, fails, and the type is skipped after three tries. Every sync then has a failed type, so the "data fresh" flag stays false and `lastSyncAt` (which reloads the activity list) stops moving.

This is the "One activity that always fails blocks the activities catch-up" entry in `docs/future-issues.md`. You decided not to work around it until Garmin failures have been seen.

**Question:** keep this as is?

**Answer:** keep it: there is no precedent of such a failure, so any fix would be a guess (owner, 2026-12-18).

## 6. A fetch history that starts after the last good catch-up leaves a gap

When a fetch history finishes, it records a successful catch-up for every type dated at the day it was asked (`to_day`). The next sync catches up from there. If the picked start date is later than a type's last successful catch-up, the days in between are never fetched.

Example: catch-ups fail all week from 12-10 (a Garmin outage). On 12-18 you run a fetch history from 12-17. It finishes and records a catch-up at 12-18. Days 12-10 to 12-16 stay missing for every type, and no later sync fetches them.

**Question:** what should happen to those days?

**Answer:** fine as is for now. Idea: store the fetch history requests permanently, to know how far back a fetch was ever tried (owner, 2026-12-18; when to build it is open).
