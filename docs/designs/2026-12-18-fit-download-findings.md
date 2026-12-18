# Activity file download: what Garmin returns

Investigated 2026-12-18, after Garmin removed the activity details endpoint (`/activity-service/activity/{id}/details` answers 404 for every activity) and splits stopped (`docs/designs/2026-12-18-syncer-package-design.md`, "Splits are not fetched for now"). Nothing is decided here.

## The request

- `GET /download-service/files/activity/{id}`, through the library's `Client.DownloadActivity(ctx, id, w)` (garmin-connect v0.1.0). It works with the app's key.
- One request per activity. For the 2026-12-16 threshold run (id 25411936598, 11.26 km, 1 h): a 147 KB ZIP holding one file, `25411936598_ACTIVITY.fit` (351 KB).

## What the FIT file holds (that run)

| Message | Count | Notes |
|---|---|---|
| `record` | 3643 | one per second: time (253), distance (5, cm), heart rate (3), cadence (4), speed (73, mm/s), altitude (78), power (7), position (0, 1), and more |
| `lap` | 16 | the watch's laps: here the workout steps (1000 m, 678 m, …), each with elapsed time, distance and many summary fields |
| `split` | 48 | Garmin's own split messages (newer FIT profile) |
| `session` | 1 | whole-run summary: 4145 s elapsed, 11256.27 m |
| `event`, `device_info`, `time_in_zone`, … | many | timer start/stop, devices, zones |
| message 233, 534 | 4178, 3643 | not in the public FIT profile |

- The per-second `record` data carries the values the app computed splits from before (time and distance per second, plus heart rate, cadence and altitude).
- The file also has the watch's laps, which the Garmin API never gave (the MCP notes "Garmin does not expose laps").

## Not checked yet

- A FIT parser for Go: the library and the app have none. This probe read the file with a throw-away Python script.
- Other activity types (strength, treadmill without GPS), and older activities.
- Whether every activity downloads, and how the request counts against Garmin's rate limit.
