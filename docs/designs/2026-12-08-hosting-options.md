# Hosting options

Status: open · 2026-12-08. Notes for when hosting comes back. Nothing here is decided, apart from what the "Where we are" section says.

## Where we are

- Fly is dropped: Garmin blocked Fly's servers.
- The app was tried on Google Cloud Run, from an uploaded image.
- Diana picked a Compute Engine VM, then paused hosting: **the app runs only locally until everything is sorted out.**

## Why not Cloud Run

Cloud Run has no normal disk, and SQLite needs one. The ways to give it storage:

- **Inside the container.** That's memory only, so every idle stop wipes the database. The 12-month Garmin backfill reruns on every start, and chats and memory are lost.
- **A Cloud Storage bucket mounted as a volume.** The data survives, but SQLite isn't safe on it. The mount doesn't support SQLite's file locking, and WAL mode needs shared memory the mount doesn't have. Expect corruption or lost writes.
- **Filestore (network disk).** SQLite works on it, but it costs about $200/month at the minimum size, far over the budget (less than a Strava subscription).

Cloud Run also needs:
- "CPU always allocated", or the sync worker stalls between requests.
- Max instances = 1, or two copies write the same database.

Not checked: where the database lived in the Cloud Run trial (`gcloud run services describe` would show it).

## Options

- **A. Small Compute Engine VM (Diana's pick before the pause).**
  - The free tier covers one `e2-micro` with a 30 GB standard disk in `us-west1`, `us-central1` or `us-east1`.
  - SQLite sits on a real disk, and the app doesn't change. The sync worker runs freely.
  - Costs: you look after the VM (updates, Docker), and it's always on (free at this size).
- **B. Cloud Run + Litestream.**
  - Litestream copies every SQLite change to a Cloud Storage bucket about every second, and restores the latest copy on start. It costs pennies.
  - Costs: one more moving part in the image, about a second of writes can be lost if the instance is killed, and start-up is slower while it restores. Still needs max 1 instance and CPU always allocated.
- **C. Hosted Postgres** (Cloud SQL from about $10/month, or a free tier elsewhere).
  - The SQL is already kept Postgres-friendly.
  - Costs: real code changes (a new driver, and migrations tested on Postgres). The biggest job of the three.

## VM setup links (option A)

1. Free tier limits: https://cloud.google.com/free/docs/free-cloud-features#compute
2. Create the VM: https://cloud.google.com/compute/docs/instances/create-start-instance (Debian, `e2-micro`, standard disk, allow HTTP and HTTPS traffic).
3. Docker on Debian: https://docs.docker.com/engine/install/debian/
4. Caddy on Debian: https://caddyserver.com/docs/install#debian-ubuntu-raspbian

Watch out for:
- Only the standard disk is free. A balanced or SSD disk costs money.
- Only 1 GB of outbound traffic a month is free. Garmin downloads are inbound.
- A static external IP is free while it's attached to a running VM.

## Open questions for the VM

- **How the app and Caddy run:**
  - (a) One compose file with both containers, plus a `Caddyfile` in the repo. Setup is `docker compose up -d`. Suggested pick: one command, easiest for others to copy.
  - (b) Caddy installed on the VM with apt, and the app in Docker.
  - (c) Plain `docker run` for the app, with Caddy on the host.
  - The unpushed `docker-compose` branch (`compose.yaml`, `make compose`) is a starting point for (a).
- **Login rate limit behind Caddy:** every request arrives from Caddy's address. The app must trust `X-Forwarded-For` only when it comes from Caddy. Trusting it from anyone lets the limit be dodged, and trusting nothing makes all clients share one limit.
- **Domain:** Caddy's automatic HTTPS needs a domain pointing at the VM. A free option is `<ip-with-dashes>.sslip.io`.
- **Logs:** text or JSON on the VM.
