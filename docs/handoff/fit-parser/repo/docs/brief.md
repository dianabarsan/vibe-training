# FIT parser library: starting brief

Written 2026-12-18 in vibe-training, to start a new repo for a Go library that reads FIT files. **Nothing in this brief is a decided design.** It holds the facts found so far, what vibe-training needs, and the questions the owner answers in that repo's brainstorm. Sketches are marked "not decided".

## Why

Garmin removed the activity details endpoint (`/activity-service/activity/{id}/details` answers 404 for every activity, old ones too). vibe-training computed each run's splits from that endpoint's per-second data, so splits stopped (vibe-training `docs/designs/2026-12-18-syncer-package-design.md`, "Splits are not fetched for now").

The activity file download still works: `GET /download-service/files/activity/{id}`, through `Client.DownloadActivity(ctx, id, w)` in `github.com/dianabarsan/garmin-training/garmin-connect` v0.1.0. It returns a ZIP with the activity's FIT file. A Go library that reads that file would bring splits back.

## What vibe-training uses today

Its splits came from Garmin's per-second series: for each second, the elapsed time and the distance, plus heart rate, cadence and elevation. A split is the time, pace, heart rate, cadence and elevation for each kilometre, computed by vibe-training itself (`internal/activities`, `FetchSplits`, from the library's `ActivitySeries`). Garmin never exposed laps through the API.

## What was found in one file (probe, 2026-12-18)

The 2026-12-16 threshold run (11.26 km, 1 h): a 147 KB ZIP holding `<id>_ACTIVITY.fit`, 351 KB. Read with a throw-away script; details in vibe-training `docs/designs/2026-12-18-fit-download-findings.md`.

**File layout seen:**
- A 14-byte header: header size, protocol and profile version, data size (4 bytes, little-endian), the text `.FIT`, then a header CRC. The data ends with a 2-byte file CRC (not checked by the probe).
- Then records, one after the other. Each starts with a 1-byte header:
  - bit 7 set: a compressed-timestamp data record (local message type in bits 5–6);
  - bit 6 set: a definition record (local type in bits 0–3; bit 5 set means developer fields follow);
  - otherwise: a data record for the local type's last definition.
- A definition holds: reserved byte, architecture (0 little-endian, 1 big-endian), the global message number (2 bytes), the field count, then 3 bytes per field (field number, size, base type). With developer fields: a count, then 3 bytes each.
- Local types are redefined during the file; a data record uses the latest definition.

**Messages in that file:**

| Message (global number) | Count | Notes |
|---|---|---|
| `record` (20) | 3643 | one per second |
| `lap` (19) | 16 | the watch's laps; here the workout steps (1000 m, 678 m, …) |
| `split` (312) | 48 | Garmin's own splits (newer profile) |
| `session` (18) | 1 | the whole run: 4144.993 s elapsed, 11256.27 m |
| `event` (21), `device_info` (23), `time_in_zone` (216), `device_settings` (2), `activity` (34), `file_id` (0), `file_creator` (49), … | various | |
| 233, 534 | 4178, 3643 | not in the public profile |

**`record` fields seen and how they decoded:**

| Field (number) | Raw | Meaning |
|---|---|---|
| timestamp (253) | 1166344789 | seconds since 1989-12-31 00:00 UTC (add 631065600 for Unix time): 2026-12-16 08:39:49 UTC, the run's start |
| distance (5) | 1125627 | centimetres: 11256.27 m |
| heart_rate (3) | 161 | bpm |
| cadence (4) | 91 | steps per minute per foot (×2 for running cadence) |
| enhanced_speed (73) | 2721 | mm/s: 2.721 m/s |
| enhanced_altitude (78) | 2926 | (raw / 5) − 500: 85.2 m |
| power (7) | 201 | watts |
| position_lat, position_long (0, 1) | 545948733 | semicircles (× 180 / 2³¹ for degrees) |
| many more (13, 29, 39–42, 53, 83–85, 90, 107, 134–147) | | not decoded |

**Invalid values:** a field with no value carries the base type's "invalid" pattern: `0x7FFFFFFF` (sint32), `0xFFFF` (uint16), `0xFF` (uint8). The first records had no position, distance 0 and invalid running dynamics.

## Not checked yet

- Other activity types: strength, treadmill (no GPS), cycling; older activities and other watches.
- Developer fields, compressed timestamps and big-endian definitions in a real file (the probe handled them but this file may not use them).
- The CRCs.
- How downloads count against Garmin's rate limit.

## Risks to raise in the brainstorm

- **Existing libraries:** Go FIT decoders already exist (for example `github.com/tormoder/fit` and `github.com/muktihari/fit`). Not looked at. Writing our own is a choice to make on purpose.
- **The profile is large:** Garmin's FIT profile has hundreds of messages and fields, and grows. Decoding all of it is a big scope; vibe-training needs a small part.
- **Untrusted input:** the file comes over the network. A malformed or hostile file must give an error, never a panic, an endless loop or a huge allocation.
- **Test files hold personal data:** a real activity file has GPS positions of where the owner runs. An open-source repo would publish them unless the fixtures are cleaned or made up.
- **Splits:** where the per-kilometre computation lives (the library or vibe-training) changes both repos.

## Questions for the owner (not decided)

1. What the library is for: only what vibe-training needs, or a general FIT reader?
2. Which messages and fields it decodes, and what it does with the rest (skip, return raw, error).
3. The API shape: one call that returns everything, an iterator over messages, typed structs per message, or raw fields.
4. Units: raw FIT values, or converted (metres, m/s, degrees, `time.Time`).
5. Who opens the ZIP: the library or the caller.
6. CRC: checked, or not.
7. Laps and Garmin's `split` messages: decoded? Do they replace vibe-training's own per-kilometre splits?
8. Test fixtures: real files (cleaned how?) or files built in tests.
9. Repo and module path, license (vibe-training is AGPL-3.0), Go version, tagged releases.
