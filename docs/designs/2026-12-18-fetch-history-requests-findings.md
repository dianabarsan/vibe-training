# Keeping fetch history requests: brainstorm record

Started 2026-12-18 from the syncer stage review, finding 6 (`docs/reviews/2026-12-18-syncer-code-review.md`): a fetch history that starts after a type's last good catch-up leaves a gap. The owner wants every fetch history request kept for good, so the app knows how far back a fetch was ever tried, and wants it built in this stage.

## Today

`fetch_history` has one row per item type (`item_type` primary key, `from_day`, `to_day`, `checkpoint`). A new fetch history deletes all rows and adds one per type; a finished one adds a `sync_log` catch-up row and deletes all rows. Resume works when rows exist. The normal sync never reads the table.

## Decided (owner)

- Rows are not overwritten (2026-12-18).
- `fetch_history` gets a column that tells requests apart, named `fetch_history_id` (owner's rule: `<table_name>_id`, 2026-12-18).
- Nothing deletes `fetch_history` rows: not a new start, not a finish (2026-12-18).
- Resume reads only the rows of the newest request (the highest `fetch_history_id`) (2026-12-18). Older unfinished requests are not resumed.
- When the newest request is finished, or there is none, resume answers 409 `nothing_to_resume` as today (2026-12-18).
- A request's finish is marked by an `ended_at` column, named as `sync_log.ended_at` and in the same time text: empty (NULL) while unfinished, set to the finish time on all of a request's rows by the finish step, in the same transaction that writes the catch-up row, once every type is done. While unfinished, each type's checkpoint still tells whether that type is done (owner, 2026-12-18; replaces the earlier boolean flag, same per-request rule).

- The gap from finding 6 stays: days a type missed before a later fetch history's start date are not fetched by the app. The user manages fetched history in the UI, which will show how far back history goes (2026-12-18).
- No route reads the kept requests in this stage; that waits for the UI design (2026-12-18).
- `fetch_history_id` is the current time when the request is made (2026-12-18). Two requests in the same microsecond are not possible, so a clash is not handled (owner, 2026-12-18). It is a number: milliseconds since 1970 (owner, 2026-12-18).
- The key is (`fetch_history_id`, `item_type`) (owner, 2026-12-18).
- Migration 12 itself is changed (it was never released; the local database is at version 10) (owner, 2026-12-18).

- A new start adds a new request; an earlier unfinished one stays and is never resumed (confirmed by the owner, 2026-12-18).

## Open


- Risk raised, not answered: if the clock is set back, a newer request gets a lower id and resume picks the older one.
- Risk raised, not answered: milliseconds are coarser than the microsecond the owner judged; two requests in the same millisecond would share an id.
