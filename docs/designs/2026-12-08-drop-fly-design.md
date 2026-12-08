# Drop Fly

Date: 2026-12-08

## Why

Garmin blocked Fly's servers, so Fly is no longer a host for this app. Hosting is paused: the app runs only locally until everything is sorted out. The hosting options are kept in `2026-12-08-hosting-options.md` (open).

## Approach

This is pure cleanup with one sensible way to do it: remove everything Fly-specific, and say plainly that the app runs locally for now. The alternative, keeping the Fly code in case Fly comes back, goes against "build only what the current stage needs".

## Remove

- **Code:**
  - `config.OnFly` and reading `FLY_APP_NAME`.
  - In login rate limiting, the `Fly-Client-IP` branch: the limit always keys on the connection's address (`RemoteAddr`), which is right locally.
  - The JSON-logs-on-Fly branch: logs are always text.
  - The tests for all of these. The IPv6 /64 keying stays, tested through `RemoteAddr`.
- **Files and settings:** `fly.toml`, plus `FLY_APP_NAME` in `.env.example` and in the README settings table.
- **Docs:**
  - **README:** the "Deploy to Fly.io" section, the Fly account requirement and the Fly mentions. It says the app runs locally for now and hosting comes later.
  - **CLAUDE.md:** hosting becomes "local only for now", the database becomes "a SQLite file", and the `fly deploy` command goes.
  - **`docs/guidelines/go.md`:** the logging rule becomes "text handler". The shutdown rule loses its Fly reason.
  - **Main design** (`2026-12-04-training-app-design.md`): the diagram and hosting lines lose Fly.
  - **Stage 3 design:** the "moving off Fly" note points to this design.

## Keep

- The `Dockerfile` and `docker build`: the image still runs locally.
- Older stage 2 designs and plans stay as written, as history.

## Not in this task

- Choosing a host and setting it up: VM, Caddy, and trusting a proxy's client IP.
- The `docker-compose` branch stays separate.

## Risk

If the app later runs behind a proxy, the login limit has to learn the real client IP again. That is decided together with hosting.

## Decided during review

- Docker publishes on `127.0.0.1` only (owner decision).
- `make run` keeps listening on all interfaces (owner decision).
- `docker run --stop-timeout 15` restores the 15 s from `fly.toml`: on stop the sync worker is cancelled at once while the server drains open requests (up to 10 s), and the database closes once both are done; 15 s leaves a few seconds for the worker's last write and the database close (owner decision).
