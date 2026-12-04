# vibe-training

A personal training app: one person, one copy, your own password. See the
[design](docs/designs/2026-12-04-training-app-design.md) for what it is for and
how it is built.

## Setup

You need Go 1.27 and Node 22.

1. Copy the settings file: `cp .env.example .env`.
2. Make a password hash. The password is never stored, only its hash:

   ```sh
   echo -n 'your password' | go run ./cmd/vibe-training hash-password
   ```

   That leaves the password in your shell history. To avoid it, start the line
   with a space (works when `HISTCONTROL=ignorespace`), or run
   `go run ./cmd/vibe-training hash-password`, type the password and press
   Ctrl-D.

   Put the output in `APP_PASSWORD_HASH`. The password can be at most 72 bytes.
3. Make a session secret and put it in `SESSION_SECRET`:

   ```sh
   openssl rand -base64 48
   ```

   Changing `SESSION_SECRET` later logs out every device.

## Run locally

After the setup above, `make run` builds the web app and starts the server on
http://localhost:8080.

For frontend work with live reload, run `make run` in one terminal and
`cd web && npm run dev` in another, then open http://localhost:5173. The dev
server sends `/api` and `/healthz` requests to the Go server.

## Settings

Settings are environment variables. Locally they live in `.env`; on Fly they are
secrets. `.env.example` lists them all.

| Setting | Required | What it does |
| --- | --- | --- |
| `PORT` | no | Port the server listens on. Default `8080`. |
| `APP_PASSWORD_HASH` | yes | bcrypt hash of your password, from `hash-password` above. |
| `SESSION_SECRET` | yes | Secret that signs login cookies. At least 32 bytes; generate it with `openssl rand -base64 48`. Keep it private. |
| `COOKIE_SECURE` | no | Default `true`, so the login cookie is sent only over HTTPS. Set `false` only when you run on `http://localhost`, where browsers would otherwise drop the cookie. Never copy `false` into your Fly secrets. |
| `FLY_APP_NAME` | no | Fly sets this automatically. When it is present, logs are JSON and the login limit uses the client address Fly reports. Do not set it yourself. |

## Developer notes

- `web/package.json` has an npm `overrides` entry that lets
  `eslint-plugin-jsx-a11y` use our ESLint 10. Its latest release (6.10.2)
  still lists only ESLint 9 as a peer, which npm marks as unsupported, but the
  plugin works with ESLint 10. Remove the override once a release of
  `eslint-plugin-jsx-a11y` lists ESLint 10 as a peer.
