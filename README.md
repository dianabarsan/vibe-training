# vibe-training

A personal training app: one person, one copy, your own password. See the
[design](docs/designs/2026-12-04-training-app-design.md) for what it is for and
how it is built.

## What this is

I train with a mix of running and strength training and track my health with a
Garmin watch. No app I have found adapts training to my sleep, HRV and the
training I already do across both. This app will plan my running from my
recovery and total training load, and watch my strength training without
planning it.

It is open source and self-hosted: you run your own copy (on your own
computer for now) with your own password and keys. Each copy has one user.

## Status

Stages 1 to 3 of 10 are done: login, Garmin data in (a Data page showing the
sync), chat with your data (a Chat page), memory (a Memory page), and search of
past chats. The stages:

1. Bare app: Go server and React page in one program, with login.
2. Garmin data in: a fetch history you start yourself, then ongoing sync, stored in SQLite.
3. Chat with context: 3a design, 3b chat with data, 3c memory and 3d past search are done.
4. Model evals: compare models on my data and set the default model.
5. Dashboards and calculations: training history and health status.
6. Strength load, basic: exercise-to-muscle mapping, load per muscle, "days since X".
7. Suggest a run: suggestions and corrections to past search.
8. Context improvements: summaries, other context options if needed, and `garmin-mcp` detail.
9. Strength load, full.
10. Suggest a workout: information only, points out muscle groups not trained in a while.

The app stores your Garmin data in a SQLite file and lets you chat about it. It runs on your own
computer for now; hosting comes later.

## What you need

- Go 1.27 and Node 22 (to run locally).
- Docker (optional, to run the app as an image).

## Setup

1. Copy the settings file: `cp .env.example .env`. Write each value in `.env`
   as is, without quotes (`APP_PASSWORD_HASH=$2a$10$...`): `make run` and
   `docker run --env-file .env` both read the line literally, so quotes would
   become part of the value.
2. Make a password hash. The password is never stored, only its hash:

   ```sh
   read -rs PW && printf %s "$PW" | go run ./cmd/hash-password; unset PW
   ```

   Type the password and press Enter. It is not shown on screen and does not go
   into your shell history (works in bash and zsh).

   Put the output in `APP_PASSWORD_HASH`. The password can be at most 72 bytes.

3. Make a session secret and put it in `SESSION_SECRET`:

   ```sh
   openssl rand -base64 48
   ```

   Changing `SESSION_SECRET` or `APP_PASSWORD_HASH` later logs out every
   device. Logging out only clears this browser's cookie: a copy of the cookie
   stays valid until it expires (30 days) or one of those two settings changes,
   so change your password if you think a cookie was stolen.

4. Optional: connect Garmin. Create a Personal API key at
   https://connect.garmin.com/app/settings/personalApiToken and put it in
   `GARMIN_API_KEY` in `.env`, without quotes. Keep it only in `.env` (or your
   secrets); never commit it or paste it anywhere else. Without a key the app
   runs and the Data page says Garmin is not connected.

5. Optional: connect a chat model. The Chat page talks to any
   OpenAI-compatible API that supports tool calling. The default is
   OpenRouter: make an account and a key at https://openrouter.ai/keys, then put
   it in `LLM_API_KEY` in `.env`, without quotes, and keep it as private as the
   Garmin key. `LLM_BASE_URL` (default `https://openrouter.ai/api/v1`) and
   `LLM_MODEL` (default `google/gemini-3.8-flash`) can stay as they are. That
   model costs about $0.83 per 1M input tokens and $4.13 per 1M output tokens
   (checked 2026-12-08). Without a key
   the app runs and the Chat page says "LLM not connected: set LLM_API_KEY".

## Run locally

After the setup above, `make run` builds the web app and starts the server on
http://localhost:47813.
`make run` listens on every network interface, so other devices on your network
can reach it over plain HTTP (handy for testing from your phone). Logging in
from another device over plain HTTP needs `COOKIE_SECURE=false`, and then your
password and session cookie cross the network unencrypted: only do it on a
network you trust.

For development, `make dev` starts both servers with live reload, then open
http://localhost:47814. The Go server (on 47813) rebuilds and restarts when Go
code or a migration changes, using [air](https://github.com/air-verse/air)
(pinned in `go.mod`, nothing to install). The Vite dev server (on 47814)
updates the page as you edit the React app and sends `/api` and `/healthz`
requests to the Go server. Ctrl-C stops both.

The database is a SQLite file, `data/vibe-training.db` by default (the `data/`
folder is created by `make run` and is not committed). Set `DATABASE_PATH` to put
it elsewhere.

## The Data page

After login, open the Data page. It has a Refresh button, the fetch history
controls and a list of the latest activities. A run expands to show its splits.

A run's splits are the laps your watch recorded, one split per lap, read from
the run's activity file (FIT). A lap longer than 1 km is cut into kilometres
(1.6 km gives 1 km and 0.6 km), each worked out from the file's per-second
records. The sync downloads each run's file once, when
the run is new, and again when you edit the run's distance, duration or type
in Garmin Connect. Files are kept zipped in the database (about 150 KB per
hour of running), so they can be read again later without asking Garmin. If
Garmin throttles a download, rejects the API key or denies access, a later sync
tries again. Any other failed download (including a file larger than 32 MiB)
is not tried again until the run changes: the run shows no splits, a file
stored before is kept with its splits, and the failure is logged in the errors table. A file the app
can't read (broken, or laps out of time order) is handled the same way.
Only runs get a file; other activities don't.

Runs stored before this version keep the splits they had and get no file. Each
run in the list has its own Refresh button: it syncs that run's day again,
the same way a sync does. Activities Garmin no longer lists are deleted (their
files stay), the selected run gets its file again (this is how a run stored
before this version gets one), a failed download keeps a file stored before and its splits,
and an activity that is no longer a run loses its file and splits. The button
shows nothing more; a failure is only written to the browser console. It is
refused while Garmin is throttling, after Garmin rejected the key or denied
access, and when Garmin is not connected. Pressing Stop also clears the
refreshes still waiting.

**First run:** the sync does nothing until you fetch your history once. Pick a
date in "Fetch history from" and press "Fetch history". The app then fetches
everything from that date to today, one calendar month at a time per data type
(sleep, daily summaries, HRV, VO2 max, then activities). Garmin limits how fast
data can be fetched, so a long history takes a while. When it finishes, the
normal sync takes over. If you upgrade from an earlier version, your stored data
stays, but you also need to fetch your history once before the sync runs again.

If a fetch history stops before the end (you pressed Stop, Garmin throttled it,
a data type failed or the server stopped), press "Resume fetch history": it
goes on from where each data type stopped. Nothing resumes it by itself.

A sync runs when the server starts, when you open the app, every 15 minutes
while the app is open, and when you press Refresh. The first sync of each day
catches up from the last successful one; later syncs that day fetch only today
(sleep, daily summary and activities; HRV only until today's value is stored;
VO2 max not again that day). A data type whose catch-up fails three times in a
day (a throttle or a stop doesn't count) is skipped until the next day. While a
sync runs the page says "Syncing…" and the buttons are disabled. If Garmin
throttles the app, the sync waits 5 minutes (buttons still disabled) and starts
again by itself. If Garmin rejects the key (401) or denies access to the data
(403), syncing stops until the server restarts; the reason is in the server log
and the `errors` table. A fetch history start date after today is refused with
"bad date".

The sync history is in the server log and in the `sync_log`, `sync_log_detail`
and `errors` tables
of the database. To see the latest errors:

```sh
sqlite3 data/vibe-training.db 'select * from errors order by at desc limit 20'
```

## The Chat page

Open the Chat page to ask about your training and health in plain words ("how
did my sleep look this week?", "compare my last two long runs"). The model does
not get your data up front. It reads it through tools, when it needs it:
`list_activities`, `get_activity`, `get_sleep`, `get_daily`, `get_hrv` and
`get_vo2max`. Each tool call shows as a line in the chat, and a grey
"Thinking…" line shows while the model works. A model call times out after
120 seconds.

- **New chat** starts a Garmin sync, so the model sees fresh data.
- While a sync runs, Send is disabled and the page shows "Syncing…" with a
  **Stop sync and use old data** button. Stopping lets you send at once with the
  data already stored; the next sync picks up where it stopped.
- You can send another message while the model is still working. The call in
  progress finishes, then the model answers your new message.
- Without `LLM_API_KEY` the page says "LLM not connected: set `LLM_API_KEY`" and
  sending answers 503.

The chat look is provisional and may change.

## The Memory page

Press **Memory** on the Home page to tell the app about yourself: your goal,
your injuries and your training style. Write it in the **About me** box and
press Save. Each save stores a new version, and the page lists all versions
with their dates. The model then splits the text into short entries in the
background. The page does not refresh by itself: reload it to see the result.
While the split runs, the page says "Splitting…". If it fails, the page says
"split failed: <reason>" and shows a **Split again** button (only when
`LLM_API_KEY` is set). Saving an empty
box clears About me.

Entries split from your text are read-only. To change them, edit the About me
box and save. The model can also save entries during chats (facts and coach
notes, shown in the chat as "Saved <key>: <text>" or "Forgot <key>: <reason>").
You can edit or delete those on the Memory page.

Without `LLM_API_KEY` the About me text is saved and the page says "not split
yet: LLM not connected". It is split at the first start with a key.

## Searching past talk

The model can look back through your past chats and old memory entries. When
you refer to something from before ("my ankle again"), it calls `search_past`
with a few words. It finds your past messages, its own past final replies and
memory entries that were replaced or deleted, by meaning, and shows up to 5
hits with the date each was said. It leaves out the chat you are in. To read
around a hit it calls `get_chat` with the hit's chat. Both calls show as lines
in the chat, for example `search_past "ankle pain"` or `get_chat 7`. Search does not
cover Garmin data: the model reads numbers through the data tools.

A background worker turns your texts into vectors with an embeddings model
(`EMBEDDING_MODEL`, same provider and key as the chat). It starts with the app
and embeds new texts as they come, then embeds older ones in batches. Search
needs `LLM_API_KEY`. A hit must score above `SEARCH_CUTOFF` (0 up to, but not including, 1,
default 0.35).

To change the model, set `EMBEDDING_MODEL` in `.env` and restart. Every piece is
then embedded again in the background, and the server logs progress (one line
per 100 pieces, plus a line at the end or on a failure). Chat keeps working the
whole time, but `search_past` finds only the pieces already embedded with the
new model until the job ends. Check progress with the status route below.

To see how far the worker has got, call `GET /api/history/status` by hand. It
needs login. Log in with curl, which keeps the cookie in a file (on
`http://localhost` set `COOKIE_SECURE=false`, so curl keeps it), then call the
route with it:

```sh
curl -c cookies.txt -H 'Content-Type: application/json' \
  -d '{"password":"YOUR_PASSWORD"}' http://localhost:47813/api/login
curl -b cookies.txt http://localhost:47813/api/history/status
```

```json
{
  "model": "openai/text-embedding-3-small",
  "embedded": 1240,
  "pending": 2560,
  "running": true,
  "error": ""
}
```

`embedded` counts the texts embedded with the current model. `pending` counts
the ones not yet embedded with it (new, failed or from an old model). `running`
is true while the worker is working. `error` is the last failure's message, and
empty when the last run was fine.

## Privacy

The chat sends data to the model provider (OpenRouter by default).

- **Goes to the provider:** your chat messages and the Garmin fields the tools
  return (such as sleep, HRV, activity numbers, activity names and place
  names).
- **Also goes to the provider:** your About me text and your memory entries
  (keys and texts) in each split call, and your memory entries in every chat
  call.
- **Also goes to the provider:** your past messages, the model's final replies
  and replaced or deleted memory entries, for embedding, and each search query.
- **Never goes:** your name from Garmin's owner fields, GPS data, your Garmin
  key and your app password. The LLM key itself is sent to the provider, as
  your login there. Anything you type, or put in an activity name, does go.
- The provider's privacy policy applies to what it receives. For OpenRouter,
  check your data settings at https://openrouter.ai/settings/privacy.
- To keep everything on your machine, run a local OpenAI-compatible server such
  as Ollama and set `LLM_BASE_URL` to its `/v1` URL (for Ollama,
  `http://localhost:11434/v1`) and `LLM_MODEL` to a local model. The model must
  support tool calling.

## Run with Docker

Run the image on your computer. Do the [Setup](#setup) steps first.

```sh
docker build -t vibe-training .
mkdir -p data
docker run --rm --stop-timeout 15 --user "$(id -u):$(id -g)" -p 127.0.0.1:47813:47813 -v "$PWD/data:/data" --env-file .env vibe-training
```

`--stop-timeout 15` gives the app 15 s to stop when the container stops. On
stop, the sync worker is cancelled at once while the server drains open requests
(up to 10 s); the database closes once both are done. 15 s leaves a few seconds
for the worker's last write and the database close. Docker's default is 10 s.

With this Docker command the app is reachable only from this computer: other devices on the network can't
reach it, so the login limit, which all connections share inside Docker, only
covers you. The `-p 127.0.0.1:47813:47813` mapping assumes the default `PORT`;
if `.env` sets another `PORT`, change both numbers to match.

Run only one copy at a time against a database: the login limit is kept in
memory, and only one program may write to the SQLite file.

The `-v` keeps the database in `./data` on your computer. Without it the
database lives inside the container and is lost when the container is removed.
`--user` makes the container run as you, so it can write to `./data`, the same
folder `make run` uses.

In Docker the server's time zone is usually UTC, so set `TZ` in `.env` (for
example `TZ=Europe/Bucharest`) to get your calendar days right.

Keep `COOKIE_SECURE=false` in `.env` for this, since you open it over
`http://localhost`. Without an env file the program prints the missing settings
and exits with status 1.

## Configuration reference

Settings are environment variables. They live in `.env`. `.env.example` lists them all.

| Setting             | Required | What it does                                                                                                                                                      |
| ------------------- | -------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `PORT`              | no       | Port the server listens on. Default `47813`.                                                                                                                      |
| `APP_PASSWORD_HASH` | yes      | bcrypt hash of your password, from `hash-password` above.                                                                                                         |
| `SESSION_SECRET`    | yes      | Secret that signs login cookies. At least 32 bytes; generate it with `openssl rand -base64 48`. Keep it private.                                                  |
| `COOKIE_SECURE`     | no       | Default `true`, so the login cookie is sent only over HTTPS. Set `false` only when you run on `http://localhost`, where browsers would otherwise drop the cookie. |
| `GARMIN_API_KEY`    | no       | Garmin Personal API key from https://connect.garmin.com/app/settings/personalApiToken. Empty means not connected. Keep it private.                                |
| `LLM_BASE_URL`      | no       | Base URL of an OpenAI-compatible chat API. Default `https://openrouter.ai/api/v1`. A local server such as Ollama keeps chat data on your machine.                 |
| `LLM_API_KEY`       | no       | Key for that API (OpenRouter: https://openrouter.ai/keys). Empty means the Chat page says "LLM not connected". Keep it private.                                   |
| `LLM_MODEL`         | no       | Model name. Default `google/gemini-3.8-flash`. It must support tool calling.                                                                                      |
| `EMBEDDING_MODEL`   | no       | Embeddings model for searching past talk, on the same provider and key as the chat. Default `openai/text-embedding-3-small`.                                      |
| `SEARCH_CUTOFF`     | no       | A search hit must score above this, 0 up to, but not including, 1. Default `0.35`.                                                                                                 |
| `DATABASE_PATH`     | no       | Where the SQLite file lives. Default `data/vibe-training.db`; the Docker image sets `/data/vibe-training.db`.                                                     |
| `TZ`                | no       | Time zone for your calendar days, an IANA name such as `Europe/Bucharest`. Default: the server's zone (UTC in Docker).                                            |

## Running the tests

```sh
make test   # Go tests (with the race detector) and the web tests
make test-go   # only the Go tests, one line per test
make test-web  # only the web tests
make lint   # golangci-lint, go fix, govulncheck, ESLint, Prettier, TypeScript
```

## License

AGPL-3.0 (see `LICENSE`). If you change this program and let other people use it
over a network, for example on a server, you must offer them the source
of your changed version.

## Developer notes

- `web/package.json` has an npm `overrides` entry that lets
  `eslint-plugin-jsx-a11y` use our ESLint 10. Its latest release (6.10.2)
  still lists only ESLint 9 as a peer, which npm marks as unsupported, but the
  plugin works with ESLint 10. Remove the override once a release of
  `eslint-plugin-jsx-a11y` lists ESLint 10 as a peer.
