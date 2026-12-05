# Stage 2: Garmin data in — design

Status: approved · 2026-12-04
Parent design: `docs/designs/2026-12-04-training-app-design.md` (stage 2 of 8)

## Why

Every later stage (dashboards, strength load, running performance, the LLM's context) reads training and health history. This stage gets that history out of Garmin once, keeps it in the app's own database permanently, and keeps it up to date. The Data page exists so I can check the data is right before anything is built on top of it.

## Goals

- **One-time backfill of the last 12 months**, started automatically the first time the app has a Garmin key:
  - all activities, every type (runs, strength with per-exercise totals, cycling and the rest);
  - per-km splits for every run;
  - daily health: sleep, HRV, resting heart rate, VO2 max.
- **Resumable.** If the program stops mid-backfill (Ctrl-C, a crash, Fly stopping an idle machine later), the next start continues from the last saved item. Nothing is fetched twice unless it needs refreshing.
- **Ongoing sync.** After the backfill, a sync fetches only what's new. It runs when the server starts, when the Data page opens, and when I press Refresh.
- **Sync window.** Every sync re-fetches the last 2 days, or every day since the last sync if that gap is longer. That completes health data that fills in late (today's resting heart rate, last night's sleep) and catches recent edits and deletions in Garmin Connect.
- **Fetch another year.** A button extends history 12 months further back and backfills that year the same way. It is available once the first backfill has finished, and pressing it again while an extension is in progress does nothing.
- **Stored permanently** in SQLite. Garmin's original data is kept next to the app's own columns, so later stages can work out new numbers without fetching again.
- **A small Data page** (behind login):

```
┌─ Data ──────────────────────────────────────────┐
│ Garmin: connected · last sync 2 min ago [Refresh]│
│ Backfill: ███████████░░░░  142 / 210 runs split  │
│                                                  │
│ Stored: 210 runs · 96 strength · 31 other        │
│         365 days of sleep / HRV / resting HR     │
│ History from: 2025-12-04   [Fetch another year]  │
│                                                  │
│ Latest activities                                │
│ Wed 3 Dec  Run       10.2 km  5:31/km   [splits] │
│ Tue 2 Dec  Strength  52 min   7 exercises        │
│ Mon 1 Dec  Run        6.0 km  6:05/km   [splits] │
│ …                                                │
└──────────────────────────────────────────────────┘
```

  - Status line: not connected (no key) / key rejected / syncing / throttled by Garmin, retrying at HH:MM / up to date, with the last sync time; plus "N items couldn't be fetched" and any data type Garmin won't provide. The page updates by itself; no reload needed.
- **A sync log** in the database records every throttle and every failed item (see "Calls I made"), so I can see how often it happens and reassess the approach if it's frequent.
  - Backfill progress while it runs (phase and count).
  - Counts per activity type and number of days with health data; the date history starts from.
  - The latest 20 activities; a run expands to show its computed splits (distance, time, pace, average heart rate).
  - Refresh and "Fetch another year" buttons, disabled while a sync is running; "Fetch another year" also stays disabled until the first backfill has finished.
- **README** explains how to get a Garmin Personal API key and the new settings, for someone setting up their own copy.

## Non-goals

- Dashboards, charts, calculations (volume, load, trends, best efforts): stage 3 and later.
- Strength muscle mapping: stage 4.
- Per-second series stored for every activity: fetched on demand later, only used now to compute run splits.
- Deploying to Fly, the Fly volume and backups to object storage: deferred to a later stage (decided 2026-12-04). The database is tested locally in this stage, both with `make run` and in the local Docker image.
- A schedule for syncing. (The only timer is the 5-minute retry after throttling.)
- A page for reading the sync log: the log is in the database and in the server logs for now.
- Changes to `garmin-training`: the library already has everything needed.

## Anti-goals (failure even if it works)

- The Garmin key leaks: into logs, the browser, the repo, or an error message.
- An interrupted backfill starts over, or leaves half-written data that later stages would trust.
- The backfill hammers Garmin and gets the key throttled or blocked.
- The Data page shows numbers that don't match Garmin Connect.
- A broken or missing key stops the app from starting. (The app must still start and log in; the Data page explains the problem.)
- Real Garmin calls in `make test`.

## Constraints

- Everything in the stage 1 guidelines (`docs/guidelines/`), the review loop, and 95% test coverage per `internal/` package and for the web app.
- Local ports: app 47813, Vite dev server 47814. Never 8080.
- Single-user app; all new API routes are behind login.
- Storage stays portable to Postgres: standard SQL, migrations replayable on Postgres.
- New Go dependencies allowed this stage (each justified in its commit message): `github.com/dianabarsan/garmin-training/garmin-connect` v0.1.0, `modernc.org/sqlite`, `github.com/pressly/goose/v3`.

## Approaches considered

| Approach | Trade-off | Decision |
|---|---|---|
| **A. Background worker inside the server.** One worker does the backfill and syncs, saving progress in SQLite after each item. The Data page polls its status. | Fits "one program"; resuming comes free from saved progress; nothing extra to run. | **Chosen** |
| B. Sync inside the page request. | The backfill takes minutes, longer than the server's 30s write timeout. | Dropped |
| C. Separate `vibe-training sync` command, run by hand or on a timer. | Fly can't run timers while the machine sleeps; one more thing to run. | Dropped |

## Decided (with me)

- Approach A.
- Data page as sketched above.
- Storage: `modernc.org/sqlite` (pure Go, keeps `CGO_ENABLED=0` and the small static image), `goose` migrations embedded in the binary, plain SQL with `database/sql`, no ORM.
- Garmin access through `garmin-connect` v0.1.0 with `auth.NewTokenSource(GARMIN_API_KEY)`. Run splits via `ActivitySeries(id)` then `.Splits(1000)`.

## Calls I made (check these)

- **Settings:**
  - `GARMIN_API_KEY`: optional. Without it the app starts normally and the Data page says "not connected". It's never logged or sent to the browser.
  - `DATABASE_PATH`: default `data/vibe-training.db`, relative to where the app runs. `data/` is git-ignored and created on start if missing.
- **Backfill starts automatically** on server start when a key is set and the backfill isn't finished.
- **Order of work:** activities list for the window → daily health for the window → splits for each run, newest first. Each phase saves progress, so a restart resumes inside the phase it stopped in.
- **Pacing:** one Garmin request at a time, relying on the library's built-in retry and backoff.
- **When Garmin says "slow down"** (`ErrRateLimited` after the library's retries) — decided with me:
  - The worker pauses and **retries automatically after 5 minutes**, resuming from saved progress. No page reload needed; the page shows "Throttled by Garmin, retrying at HH:MM" while waiting.
  - The wait is cancelled cleanly on shutdown; the next start resumes from saved progress.
  - Refresh during the wait does nothing extra (it would only trigger more throttling).
  - **Logged** each time: a warning in the server log and a row in the sync log with the time, the phase, and how many Garmin requests this sync run had made before the throttle. That shows whether throttling is frequent and how many requests trigger it.
- **Minimum gap between automatic syncs:** opening the Data page starts a sync only if the last one finished more than 15 minutes ago, so reloading the page can't cause throttling. Refresh always starts one (unless one is running).
- **Key rejected** (`auth.ErrInvalidKey` from the token exchange): the worker stops and the page says the key was rejected; fixing the key and restarting resumes.
- **One item keeps failing** (a 5xx on one run's series, `ErrResponseTooLarge`, a 403 on one data endpoint) — decided with me: the item is retried on the next 2 syncs; after 3 failed attempts it's marked failed with its reason and skipped, so it can't block the backfill forever. **Every failed attempt is logged** (server log and a sync log row: time, item, attempt number, reason). The page shows "N items couldn't be fetched", and Refresh retries them once more.
- **Sync log:** one table recording throttles and failed attempts (time, kind, phase, item, attempt, requests so far, reason). It never contains the Garmin key or tokens. Rows are kept; it's small. A 403 from a data endpoint marks that data type as unavailable (shown on the page) instead of stopping everything; only a rejected key stops the worker. A refused data type's missing history is saved in the database; after a restart or Refresh the app asks for that type again (one request), and once Garmin allows it, its whole missing history is fetched.
- **Runs with no distance** (treadmill without a footpod, `ErrNoDistance`) are stored with no splits, not as failures.
- **Multisport activities:** child activities are included (`IncludeChildren`), so the run part of a brick or triathlon counts and gets splits.
- **What "matches Garmin Connect" means:** activity date, type, distance and duration (Garmin's "duration" field) match Garmin Connect's activity list exactly. Splits are worked out from the per-second data (the Personal API has no device laps), so they're close to, but not identical with, Garmin Connect's Splits tab, which shows device laps. The Data page labels them "computed splits".
- **Time zone:** a new optional `TZ` setting (standard IANA name, e.g. `Europe/Bucharest`) decides "today", the 12-month window and the sync window. Default: the server's local time zone, which is right when running locally. The binary embeds `time/tzdata` so the setting works in the distroless image. Every window also fetches one extra day at each end to absorb edge cases.
- **Sync window** — decided with me: from max(2 days, days since the last successful sync) ago until today (plus the one extra day at each end). The activity list and the health days in that window are re-fetched. Activities in the window that Garmin no longer returns are deleted from the app, with their splits. A run's splits are re-fetched only when its stored entry changed (distance, duration or type); if it stops being a run, its splits are deleted. Edits made in Garmin Connect to activities older than the window aren't picked up (accepted).
- **Local Docker with the database** (Fly still deferred): the image has a writable `/data` folder owned by the non-root user, and sets `DATABASE_PATH=/data/vibe-training.db`. The README's "Run with Docker" step mounts a local folder there (`-v "$PWD/data:/data"`), so the data survives container restarts. The README's Fly section says to wait for the deploy stage, because without a Fly volume the database would vanish whenever the machine stops and the 12-month backfill would rerun.
- **Unwritable database folder:** if `DATABASE_PATH`'s folder can't be created or written, the app stops at startup with a clear message naming `DATABASE_PATH`.
- **Local dates** come from Garmin's local start time, so a 23:30 run counts on that day.
- **Units:** metres, seconds, beats per minute, as Garmin returns them; the page formats them for display.
- **Polling:** the Data page asks for status every 2 seconds while a sync runs and every 5 seconds otherwise, so a sync that starts by itself (server start, the 5-minute retry after throttling) shows without a reload. Polling stops when the page is left.
- **One worker only.** Pressing Refresh while a sync runs (or waits after throttling) does nothing extra.
- **Shutdown:** the worker stops on the server's shutdown signal and never leaves a half-written item (each item is written in one transaction).

## Left to the builder

- Exact table layout, indexes and column names (keep raw Garmin JSON per activity and per health day; keep splits in their own table; keep sync progress in its own table).
- Which daily-health fields get their own columns beyond the four named (sleep, HRV, resting heart rate, VO2 max).
- How the client UI moves between Home and the Data page (prefer no router library yet unless it's clearly simpler).
- How Garmin is faked in tests (an `httptest` server for the library is a natural fit).
- Exact API paths and response shapes for the Data page.

## Known limits (accepted 2026-12-05, after the final stage review)

- When Garmin allows a refused health type again, the catch-up may re-download some days already stored (rare; about 13 extra requests).
- Refresh and "Fetch another year" can be pressed when the server will ignore them (for example with a rejected key), with no message. The Data page is temporary UI; this is revisited with the real screens.
- After logging out, the Data page's cached data stays in the browser until it reloads (same reason: temporary UI).
- The sync log's "requests so far" counts Garmin data requests only, not login-token requests.
