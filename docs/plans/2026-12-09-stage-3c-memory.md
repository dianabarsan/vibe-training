# Stage 3c: Memory — draft decisions

**Spec:** `docs/designs/2026-12-08-stage-3-chat-context-design.md` (approved). Stage 3 is four plans: 3a sync and errors (done), 3b chat with data (done), **3c memory (this plan)**, 3d past search.

This file collects the 3c decisions as they are made with Diana. The plan replaces it, keeping this section.

## Decisions

1. **Scope of 3c** (agreed): memory first, past search later in 3d. 3c covers about-me (the block, its versions, the split into entries), the model's facts and coach notes (`remember`, `forget`), `memory_archive`, memory in the prompt and the Memory page. Embeddings, `documents`, `search_past`, `get_chat` and the re-embed job wait for 3d; 3d indexes the archived rows that 3c leaves.
2. **`get_about_me_history()` is in 3c** (agreed): it reads `about_me` directly, with no embeddings.
3. **The split call uses a required tool call** (agreed): one tool, `save_entries(entries)`, sent with `tool_choice` forcing the call, so the provider checks the arguments against the schema. The LLM client gets a `tool_choice` option.
4. **The split returns `key`, `text`, `date` and `approx` per entry** (agreed): the model works out when each thing became true ("since March" → `2026-03-01`, `approx: true`), the same fields as chat entries.
5. **Block entries have `kind = fact`** (agreed): `source = block` tells them apart from chat facts; no third kind.
6. **A block entry without a date stays undated** (agreed): `date` is optional in `save_entries`; with none, `date` and `approx` stay empty. `approx` only with a date.
7. **Entry dates use `YYYY-MM-DD HH:MM:SS`, local time** (agreed, consistent with the data tools): `remember` without a date gets the moment of saving; a day-only date from the model is stored as `00:00:00`. Same format in `save_entries`, storage and the prompt.
8. **Memory goes in the system prompt as plain lines** (agreed), after the rules:
   ```
   Memory:
   About me (from my block):
   - goal: Half marathon on 12 April, under 1:50
   - injury_ankle: Left ankle sore since March, no hills (since 2026-03-01 00:00:00, approx)
   From chats:
   - bench_default (fact): Bench press default 40 kg (since 2026-11-02 18:20:11)
   - easy_target (coach note): Easy pace 6:00/km, app says 6:10. Reason: HR falling at the same pace (since 2026-11-20 19:05:42)
   ```
   A clash shows as the same key under both headings.
9. **Memory lines are sorted by key, A to Z, within each group** (agreed).
10. **An empty group is left out of the prompt** (agreed), and the whole `Memory:` section when both groups are empty.
11. **The split runs in the background** (agreed): `PUT /api/memory/me` stores the version and returns at once. The page does not poll (decision 30): it shows the split state as of when it loaded; reload to see the result.
12. **Split state lives on `about_me`** (agreed): `split_status` (`pending`, `done`, `failed`) and `split_error_id` → `errors`. A new version starts `pending`; at start the server splits the newest version if it is `pending` (this covers a save without a key). `GET /api/memory` returns `"split": {"status": ..., "error": ...}`; the page shows `pending` as "Splitting…" (or "not split yet: LLM not connected" without a key) and `failed` as "split failed: <message>".
13. **Only the newest version's split writes entries** (agreed): one split runs at a time. A split writes its entries only if its version is still the newest, checked and written in one transaction; otherwise its result is dropped and the newest version is split next. No cancelling. An older version whose split never wrote stays `pending`; the page and the start-up check only look at the newest version.
14. **Old block entries stay until a split succeeds** (agreed): the successful split replaces the `source = block` rows in its transaction; while the newest version is `pending` or `failed`, chats see the previous entries.
15. **A failed split is retried with a "Split again" button** (agreed): it calls `POST /api/memory/me/split`, which sets the newest version back to `pending` and splits it again. No new version; no automatic retry.
16. **An invalid split entry fails the whole split** (agreed): status `failed`, an `errors` row (type `model`, code `bad_split`) whose message names the problem ("entry 3: text is 412 characters, over 300"); the old entries stay (decision 14) and Split again retries.
17. **Entry checks** (agreed), for `save_entries` and `remember`:
   - `key`: lowercase letters, digits and `_`, starting with a letter, at most 40 characters
   - `text`: 1 to 300 characters
   - no key twice in one split
   - `date`: `YYYY-MM-DD HH:MM:SS` or `YYYY-MM-DD`
   - `approx` only with a date
   - at least one entry for a non-empty block
18. **An empty block can be saved** (agreed): a new empty version, no model call; the block entries are removed in the same transaction and the status is `done`.
19. **The split call sees the block and the current entries** (agreed): the chat entries and the previous block entries, keys and texts, with the instruction to reuse a key when the topic matches.
20. **`remember` returns the key and the replaced text** (agreed): `{"saved": "easy_target", "replaced": "Easy pace 6:10/km"}`, or `{"saved": "easy_target"}` for a new key. `forget` returns `{"removed": "<text>"}`.
21. **Chat action lines for memory tools** (agreed): `Saved <key>: <text>` for `remember`, `Forgot <key>: <reason>` for `forget`. A coach note's reason is not on the line; the Memory page shows it.
22. **Memory tools reuse the existing error codes** (agreed): a failed check or a missing coach-note reason → `bad_arguments`; `forget` on an unknown key → `not_found`, and on a block-only key → `not_found` with "<key> is from your about-me block; only you can change it".
23. **Block entries are read-only on the Memory page** (agreed): they show under the block as the split result; to change one, edit the block.
24. **Editing a chat entry changes text, reason, date and approx** (agreed); key and kind stay fixed. Request: `{"text", "reason", "date", "approx", "archive_reason"}`; the decision 17 checks apply.
25. **A failed split is an `errors` row with type `model`** (agreed), its `link_id` → `about_me.id`. How a split error is told apart from a chat model error: see the next decision.
26. **Split errors use split codes only** (agreed): `bad_split` (a bad entry) and `split_failed` (any provider failure; the provider's code and body go in `message` and `detail`). Type `model` with code `bad_split` or `split_failed` means `link_id` → `about_me`; every other `model` row links to a message.
27. **`get_about_me_history()` returns versions oldest first** (agreed): `{"versions": [{"date": "<created_at, YYYY-MM-DD HH:MM:SS>", "text": "..."}]}`, the current version included, empty versions as `"text": ""`. A cut result still keeps the newest versions (3b decision 19).
28. **A saved entry links to the tool row** (agreed): `memories.message_id` and `memory_archive.replaced_by_message_id` point to the `remember` / `forget` tool row (one per call).
29. **No reason on a page delete** (agreed): `DELETE /api/memory/{id}` has no body; `archive_reason` stays empty.
30. **The Memory page does not poll** (agreed, keep it simple): it shows the split state as of when it loaded; reload to see a finished split.
31. **The Memory page look is provisional** (agreed), like the Chat page (3b decision 28): plain page, the builder's picks, a design pass later.
32. **`GET /api/memory` response** (agreed): all memory, no search; two separate parts. Dates in the decision 7 format; `about_me` is `null` before the first save; `split_status` `pending`/`done`/`failed`, `split_error` empty unless `failed`; an undated entry has `"date": null`, `"approx": false`; both lists sorted by key; no `count`.
   ```json
   {
     "about_me": {
       "id": 5,
       "text": "Goal: half marathon on 12 April, under 1:50. ...",
       "created_at": "2026-12-09 10:14:03",
       "split_status": "done",
       "split_error": "",
       "entries": [
         {
           "id": 11,
           "key": "goal",
           "text": "Half marathon on 12 April, under 1:50",
           "date": "2026-04-12 00:00:00",
           "approx": false
         }
       ]
     },
     "chat_entries": [
       {
         "id": 7,
         "key": "easy_target",
         "kind": "coach_note",
         "text": "Easy pace 6:00/km, app says 6:10",
         "reason": "HR falling at the same pace",
         "date": "2026-11-20 19:05:42",
         "approx": false
       }
     ]
   }
   ```
33. **`GET /api/memory/me/versions` response** (agreed): newest first.
   ```json
   {
     "versions": [
       {
         "id": 5,
         "text": "Goal: half marathon on 12 April, under 1:50. ...",
         "created_at": "2026-12-09 10:14:03"
       }
     ]
   }
   ```
34. **New chat prompt rules** (agreed), added to the 3b rules list; search rules wait for 3d:
   ```
   - Save facts about me and your coaching judgments with remember as soon as they come up. Don't ask first.
   - A coach note needs a reason: what in my data or my words led to it.
   - Keys name the topic, not the judgment (easy_target, not easy_too_fast). Reuse the existing key for the same topic; the new entry replaces the old.
   - Never save numbers you calculated or read from tools; read them again when needed.
   - Entries "About me (from my block)" are mine. If I say something that changes one, tell me to update my block on the Memory page.
   - If a key is under both headings with different values, tell me and ask which is right.
   - Use forget when an entry is no longer true, with the reason.
   ```
35. **Split call prompt** (agreed), the system message with `save_entries` forced; current entries listed as `- key: text`, block and chat together, sorted by key:
   ```
   Split my about-me text into memory entries and save them with save_entries.

   Now: %s (local time).

   Rules:
   - One entry per topic: goal, an injury, training style, a preference. Keep my wording; shorten only to fit 300 characters.
   - Keys: lowercase letters, digits and _, starting with a letter, at most 40 characters. Keys name the topic (goal, injury_ankle, long_run_day).
   - Reuse a key from the current entries below when the topic matches.
   - Leave nothing out: every statement in my text goes into some entry.
   - date: when the thing became true, YYYY-MM-DD HH:MM:SS or YYYY-MM-DD. Leave it out when the text gives no time. Set approx true when you worked the date out from vague words ("since March", "last year").

   Current entries:
   %s

   My about-me text:
   %s
   ```
36. **Tool descriptions** (agreed):
   - **`remember`** — "Saves an entry to memory. kind: fact (about me) or coach_note (your judgment). key: lowercase letters, digits and _, starting with a letter, max 40 characters; the same key replaces the entry. text: max 300 characters. reason: required for coach_note. date: when it became true, local YYYY-MM-DD HH:MM:SS or YYYY-MM-DD; default now. approx: true when you worked the date out; only with date."
   - **`forget`** — "Removes a chat entry from memory. reason is required. Entries from my about-me block can't be removed. Returns the removed text."
   - **`get_about_me_history`** — "Returns every version of my about-me block, oldest first, each with the local date it was saved (YYYY-MM-DD HH:MM:SS). The last one is current."
   - **`save_entries`** (split call only, never offered in chat) — "Saves the entries split from the about-me text. Each: key, text (max 300 characters), date (optional, local YYYY-MM-DD HH:MM:SS or YYYY-MM-DD), approx (only with date)."
