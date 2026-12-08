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

It is open source and self-hosted: you run your own copy (on Fly.io or your own
computer) with your own password and keys. Each copy has one user.

## Status

Stages 1 and 2 of 8 are done: login, and Garmin data in (a Data page showing the
sync). The stages:

1. Bare app: Go server and React page in one program, with login, deployable to Fly.
2. Garmin data in: 12-month backfill and ongoing sync, stored in SQLite.
3. Dashboards: training history and health status.
4. Strength load: load per muscle group, "days since X".
5. LLM connection and general chat.
6. Goal, about me, and Suggest a run, with its own chat.
7. Suggest a workout (information only).
8. Context improvements (ongoing).

The app now stores your Garmin data in a SQLite file. The Fly deploy does not
have a volume for it yet, so deploy to Fly only after the deploy stage; for now
run it on your own computer.

## What you need

- Go 1.27 and Node 22 (to run locally).
- Docker (optional, to try the same image Fly runs).
- A [Fly.io](https://fly.io) account and `flyctl` (to deploy).

## Setup

1. Copy the settings file: `cp .env.example .env`. Write each value in `.env`
   as is, without quotes (`APP_PASSWORD_HASH=$2a$10$...`): `make run` and
   `docker run --env-file .env` both read the line literally, so quotes would
   become part of the value.
2. Make a password hash. The password is never stored, only its hash:

   ```sh
   read -rs PW && printf %s "$PW" | go run ./cmd/vibe-training hash-password; unset PW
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

## Run locally

After the setup above, `make run` builds the web app and starts the server on
http://localhost:47813.

For frontend work with live reload, run `make run` in one terminal and
`cd web && npm run dev` in another, then open http://localhost:47814. The dev
server sends `/api` and `/healthz` requests to the Go server.

The database is a SQLite file, `data/vibe-training.db` by default (the `data/`
folder is created by `make run` and is not committed). Set `DATABASE_PATH` to put it
elsewhere.

## The Data page

After login, open the Data page. It shows what the sync is doing and what is
stored: activities by type, health days (daily summaries, sleep, HRV, VO2 max),
how far back the history goes, and a list of activities. A run expands to show
its splits.

With a Garmin key, the app first loads the last 12 months, then keeps syncing.
The first backfill takes a while (Garmin limits how fast it can be fetched) and
the page updates by itself. Splits are computed by the app from the run's
data, so they can differ slightly from the laps your watch records in Garmin
Connect.

A sync runs when the server starts, when you open the app, every 15 minutes
while the app is open, and when you press Refresh. A failed item gets 3
attempts before it is skipped.

To fetch one more year of history, call `POST /api/data/fetch-year` once by
hand, when no sync is running (the Data page doesn't show that); a request
while a sync runs is skipped. It needs your session cookie: log in in the browser, copy the `session`
cookie value from the browser's developer tools, then run:

```sh
curl -X POST -b 'session=PASTE_COOKIE_VALUE' http://localhost:47813/api/data/fetch-year
```

For a deployed copy, use its `https` URL instead, since the app serves its
session cookie as `Secure` over HTTPS.

The sync history is in the server log and in the `syncs` and `errors` tables
of the database. To see the latest errors:

```sh
sqlite3 data/vibe-training.db 'select * from errors order by at desc limit 20'
```

## Deploy to Fly.io

Wait for the deploy stage before deploying: the Fly app has no volume for the
database yet, so data would be lost whenever the machine is replaced.

Fly builds the `Dockerfile` for you, so Go and Node are not needed on the
deploy machine. Do the [Setup](#setup) steps first, so you have a password hash
and a session secret. Deploying creates a Fly app, which can cost money.

1. Log in: `fly auth login`.
2. Create your app without deploying. Choose your own app name and region when
   asked. `--copy-config` keeps `fly.toml` and writes your choices into it:

   ```sh
   fly launch --no-deploy --copy-config
   ```

3. Set the two required secrets. Here, unlike in `.env`, use single quotes,
   because a bcrypt hash contains `$`, which the shell would otherwise expand:

   ```sh
   fly secrets set APP_PASSWORD_HASH='<your hash>' SESSION_SECRET='<your secret>'
   ```

   Do not set `COOKIE_SECURE` on Fly (it defaults to `true`, which is right for
   HTTPS), and do not set `FLY_APP_NAME` (Fly does).

4. Deploy with one machine. Fly makes two by default, but this app must run as
   one: the login attempt limit lives in memory (two machines would each allow
   their own attempts), and from stage 2 the SQLite database is on a single
   volume.

   ```sh
   fly deploy --ha=false
   fly scale count 1   # check: makes sure exactly one machine exists
   ```

5. Open `https://<your-app>.fly.dev` and log in. `/healthz` returns `ok` without
   a login.

Machines stop when idle to save money (`auto_stop_machines`). The first page
load after a quiet spell takes a few seconds while the machine starts; that is
normal. See what the app is doing with `fly logs`, and the machine state with
`fly status`.

To try the image on your computer first:

```sh
docker build -t vibe-training .
mkdir -p data
docker run --rm --user "$(id -u):$(id -g)" -p 47813:47813 -v "$PWD/data:/data" --env-file .env vibe-training
```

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

Settings are environment variables. Locally they live in `.env`; on Fly they are
secrets. `.env.example` lists them all.

| Setting             | Required | What it does                                                                                                                                                                                                |
| ------------------- | -------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `PORT`              | no       | Port the server listens on. Default `47813`.                                                                                                                                                                |
| `APP_PASSWORD_HASH` | yes      | bcrypt hash of your password, from `hash-password` above.                                                                                                                                                   |
| `SESSION_SECRET`    | yes      | Secret that signs login cookies. At least 32 bytes; generate it with `openssl rand -base64 48`. Keep it private.                                                                                            |
| `COOKIE_SECURE`     | no       | Default `true`, so the login cookie is sent only over HTTPS. Set `false` only when you run on `http://localhost`, where browsers would otherwise drop the cookie. Never copy `false` into your Fly secrets. |
| `GARMIN_API_KEY`    | no       | Garmin Personal API key from https://connect.garmin.com/app/settings/personalApiToken. Empty means not connected. Keep it private.                                                                          |
| `DATABASE_PATH`     | no       | Where the SQLite file lives. Default `data/vibe-training.db`; the Docker image sets `/data/vibe-training.db`.                                                                                               |
| `TZ`                | no       | Time zone for your calendar days, an IANA name such as `Europe/Bucharest`. Default: the server's zone (UTC in Docker).                                                                                      |
| `FLY_APP_NAME`      | no       | Fly sets this automatically. When it is present, logs are JSON and the login limit uses the client address Fly reports. Do not set it yourself.                                                             |

## Running the tests

```sh
make test   # Go tests (with the race detector) and the web tests
make lint   # gofmt, go vet, staticcheck, govulncheck, ESLint, Prettier, TypeScript
```

## License

AGPL-3.0 (see `LICENSE`). If you change this program and let other people use it
over a network, for example on your own Fly app, you must offer them the source
of your changed version.

## Developer notes

- `web/package.json` has an npm `overrides` entry that lets
  `eslint-plugin-jsx-a11y` use our ESLint 10. Its latest release (6.10.2)
  still lists only ESLint 9 as a peer, which npm marks as unsupported, but the
  plugin works with ESLint 10. Remove the override once a release of
  `eslint-plugin-jsx-a11y` lists ESLint 10 as a peer.
