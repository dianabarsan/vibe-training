# Keeping fetch history requests: brainstorm record

Started 2026-12-18 from the syncer stage review, finding 6 (`docs/reviews/2026-12-18-syncer-code-review.md`): a fetch history that starts after a type's last good catch-up leaves a gap. The owner wants every fetch history request kept for good, so the app knows how far back a fetch was ever tried, and wants it built in this stage.

## Today

`fetch_history` has one row per item type (`item_type` primary key, `from_day`, `to_day`, `checkpoint`). A new fetch history deletes all rows and adds one per type; a finished one adds a `sync_log` catch-up row and deletes all rows. Resume works when rows exist. The normal sync never reads the table.

## Decided (owner)

- Rows are not overwritten (2026-12-18).
- `fetch_history` gets a `request_id` column, to tell requests apart (2026-12-18).
- Nothing deletes `fetch_history` rows: not a new start, not a finish (2026-12-18).
- Resume reads only the rows of the newest request (the highest id in the new column) (2026-12-18). Older unfinished requests are not resumed.
- A boolean column marks a request as finished (2026-12-18). It is set on all of a request's rows by the finish step, in the same transaction that writes the catch-up row, once every type is done; while unfinished, each type's checkpoint still tells whether that type is done (owner chose this over a per-type flag, 2026-12-18).

## Open

- How `request_id` is made and what the key is.
- The new column's name: `request_id` or `history_id` (both used by the owner).
- What resume answers when the newest request is finished.
- What a new start does while an earlier request is unfinished.
- What the app does with how far back a fetch was ever tried.
