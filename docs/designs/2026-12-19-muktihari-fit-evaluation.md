# Evaluation: github.com/muktihari/fit (2026-12-19)

Tested v0.28.8 on the 2026-12-16 threshold run's FIT file (the same file as `docs/designs/2026-12-18-fit-download-findings.md`), with a throw-away program in the session scratchpad. **Decided (owner, 2026-12-19): we use this library** instead of writing our own FIT decoder.

## Facts

| Point | Found |
|---|---|
| License | BSD 3-Clause (works with AGPL-3.0) |
| Go version | needs Go 1.26; vibe-training is on 1.27 |
| Dependencies of the decoder | none outside the module (only its own packages and the standard library); the extra `go.mod` entries are for its tools and tests |
| Releases | tagged, v0.28.x series (still v0, so the API may change between minor versions) |
| govulncheck | no vulnerabilities |
| Fuzz test | yes, `FuzzDecodeEncodeRoundTrip` |
| Size | the generated message types are ~52,000 lines; a small test program builds to 4 MB |

## On the real file

- Decoded in 21 ms, no error.
- Typed results through `filedef.Activity`: 3,643 records, 16 laps, 48 splits, 1 session, 31 events.
- The values match the activity summary from Garmin: session distance 11,256.27 m, start 2026-12-16 08:39:49 UTC, sport `running`.
- Scaled getters give real units: `DistanceScaled()` in m, `EnhancedSpeedScaled()` in m/s, `EnhancedAltitudeScaled()` in m, `PositionLatDegrees()`, plus `HeartRate` and `Cadence`.
- Laps came back as the watch recorded them: 1000.0 m, 678.8 m, 1000.0 m, …, each with its average heart rate.
- Splits came back typed (`rwd_walk`, `interval_warmup`, `rwd_run`, …).

## On broken input

Every broken copy returned an error that says where it failed. None panicked.

| Input | Error |
|---|---|
| empty | `decode file header [byte pos: 0]: EOF` |
| cut inside the header (5, 13 bytes) | `decode file header [byte pos: 1]: EOF` |
| cut after the header, mid-message, at half, one byte short | `decode message [byte pos: N]: EOF` / `decode crc …: EOF` |
| one byte flipped in the middle | `crc checksum mismatch` |

## Not checked

- Strength, treadmill and other activity types.
- Whether memory use is bounded on a hostile file (only the fuzz test speaks to it).
- How active the project is and how fast issues are fixed (not looked up on GitHub).

## What it would mean for the FIT parser plan

The brief in `docs/handoff/fit-parser/repo/docs/brief.md` assumes we write the decoder. This library already does the decoding, the typed messages, the scaling, laps, splits and CRC checks. That changes the questions in the brief. The owner chose to use it (2026-12-19). No separate repo: the FIT reading goes into garmin-training (owner, 2026-12-19: "the go mcp should do it"). It goes in the library, `garmin-connect` (which vibe-training imports), not necessarily in the `garmin-mcp` server (owner, 2026-12-19). **Replaced 2026-12-22:** no library changes; vibe-training downloads, stores and parses the file itself (`docs/designs/2026-12-19-stored-fit-files-findings.md`).
