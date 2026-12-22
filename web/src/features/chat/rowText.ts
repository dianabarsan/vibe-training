// Text the Chat page builds from raw rows (decision 3: the server sends raw
// rows and the page builds the action lines itself).

import type { Row } from "../../api/chats";
import { isRecord } from "../../api/http";

function parseArgs(toolArgs: string): Record<string, unknown> {
  try {
    const parsed: unknown = JSON.parse(toolArgs);
    if (isRecord(parsed) && !Array.isArray(parsed)) return parsed;
  } catch {
    // The model sent arguments that aren't JSON; show the tool name only.
  }
  return {};
}

function stringArg(args: Record<string, unknown>, key: string): string {
  const value = args[key];
  return typeof value === "string" ? value : "";
}

// The memory tools whose line shows what was saved or removed (decision 21),
// with the argument that follows the key.
const memoryLineArgs: Record<string, { verb: string; detail: string }> = {
  remember: { verb: "Saved", detail: "text" },
  forget: { verb: "Forgot", detail: "reason" },
};

/**
 * One line naming a tool call: the tool, then its id, search query and document
 * type, date range, activity type and "(full)", e.g. "get_sleep 2026-12-01 – 2026-12-08" or "get_activity 123 (full)".
 * The memory tools read "Saved <key>: <text>" and "Forgot <key>: <reason>",
 * unless the call failed.
 */
export function actionLine(
  toolName: string,
  toolArgs: string,
  failed = false,
): string {
  const args = parseArgs(toolArgs);
  const memoryLine = memoryLineArgs[toolName];
  // A failed call saved or removed nothing, so it gets the plain tool line.
  if (memoryLine !== undefined && !failed) {
    const key = stringArg(args, "key");
    const detail = stringArg(args, memoryLine.detail);
    if (key !== "" && detail !== "")
      return `${memoryLine.verb} ${key}: ${detail}`;
  }
  const from = stringArg(args, "from");
  const to = stringArg(args, "to");
  const query = toolName === "search_past" ? stringArg(args, "query") : "";
  // search_past's type is a document type, shown after the query; remember's
  // type (fact or coach_note) is not shown; any other tool's type, such as
  // list_activities' activity type, comes after the date range.
  const type = stringArg(args, "type");
  const parts = [
    toolName,
    typeof args.id === "number" ? String(args.id) : "",
    query !== "" ? `"${query}"` : "",
    toolName === "search_past" ? type : "",
    from !== "" && to !== "" ? `${from} – ${to}` : from || to,
    toolName === "search_past" || toolName === "remember" ? "" : type,
    args.full === true ? "(full)" : "",
  ];
  return parts.filter((part) => part !== "").join(" ");
}

/**
 * Whether rows[index] is text the model wrote alongside tool calls (decision
 * 5): an assistant row followed by a tool row of the same turn.
 */
export function isInBetween(rows: Row[], index: number): boolean {
  const row = rows[index];
  if (row?.role !== "assistant") return false;
  return rows
    .slice(index + 1)
    .some((later) => later.turn === row.turn && later.role === "tool");
}
