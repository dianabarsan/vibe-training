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

/**
 * One line naming a tool call: the tool, then its id, date range, type and
 * "(full)", e.g. "get_sleep 2026-12-01 – 2026-12-08" or "get_activity 123 (full)".
 */
export function actionLine(toolName: string, toolArgs: string): string {
  const args = parseArgs(toolArgs);
  const from = stringArg(args, "from");
  const to = stringArg(args, "to");
  const parts = [
    toolName,
    typeof args.id === "number" ? String(args.id) : "",
    from !== "" && to !== "" ? `${from} – ${to}` : from || to,
    stringArg(args, "type"),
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
