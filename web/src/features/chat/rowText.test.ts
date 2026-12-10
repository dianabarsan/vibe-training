import { expect, test } from "vitest";
import type { Row } from "../../api/chats";
import { actionLine, isInBetween } from "./rowText";

test.each([
  ["remember", true, "remember"],
  ["forget", true, "forget"],
])("a failed %s call shows the plain tool line", (name, failed, line) => {
  const args = JSON.stringify({
    key: "easy_target",
    text: "Easy pace",
    reason: "gone",
  });

  expect(actionLine(name, args, failed)).toBe(line);
});

test.each([
  [
    "get_sleep",
    JSON.stringify({ from: "2026-12-01", to: "2026-12-08" }),
    "get_sleep 2026-12-01 – 2026-12-08",
  ],
  [
    "get_activity",
    JSON.stringify({ id: 123, full: true }),
    "get_activity 123 (full)",
  ],
  [
    "get_activity",
    JSON.stringify({ id: 123, full: false }),
    "get_activity 123",
  ],
  [
    "list_activities",
    JSON.stringify({
      from: "2026-11-01",
      to: "2026-11-30",
      type: "running",
    }),
    "list_activities 2026-11-01 – 2026-11-30 running",
  ],
  ["get_hrv", '{"from": "2026-12-01"}', "get_hrv 2026-12-01"],
  ["get_vo2max", "{}", "get_vo2max"],
  [
    "search_past",
    JSON.stringify({ query: "ankle pain" }),
    'search_past "ankle pain"',
  ],
  [
    "search_past",
    JSON.stringify({
      query: "ankle pain",
      kind: "user_message",
      from: "2026-10-01",
      to: "2026-11-30",
    }),
    'search_past "ankle pain" user_message 2026-10-01 – 2026-11-30',
  ],
  [
    "search_past",
    JSON.stringify({ kind: "user_message" }),
    "search_past user_message",
  ],
  ["get_chat", JSON.stringify({ id: 7 }), "get_chat 7"],
  [
    "remember",
    JSON.stringify({
      kind: "coach_note",
      key: "easy_target",
      text: "Easy pace 6:00/km",
      reason: "HR falling",
    }),
    "Saved easy_target: Easy pace 6:00/km",
  ],
  [
    "forget",
    JSON.stringify({ key: "easy_target", reason: "changed plan" }),
    "Forgot easy_target: changed plan",
  ],
  ["remember", JSON.stringify({ kind: "fact" }), "remember"],
  ["forget", "not json", "forget"],
  ["get_sleep", "not json", "get_sleep"],
  ["get_sleep", "[1, 2]", "get_sleep"],
  ["get_activity", JSON.stringify({ id: "x", type: 5 }), "get_activity"],
])("the action line of %s %s is %s", (name, args, line) => {
  expect(actionLine(name, args)).toBe(line);
});

function row(seq: number, turn: number, role: Row["role"]): Row {
  return {
    id: seq,
    seq,
    turn,
    role,
    createdAt: "2026-12-08T09:00:00Z",
    content: role === "tool" ? "" : "text",
    toolName: role === "tool" ? "get_sleep" : "",
    toolArgs: "",
    isError: false,
    errorMessage: "",
    dataFresh: true,
  };
}

test("assistant text followed by a tool row of its turn is in-between", () => {
  const rows = [
    row(1, 1, "user"),
    row(2, 1, "assistant"),
    row(3, 1, "tool"),
    row(4, 1, "assistant"),
  ];

  expect(isInBetween(rows, 1)).toBe(true);
  expect(isInBetween(rows, 3)).toBe(false);
});

test("a tool row of a later turn doesn't make a reply in-between", () => {
  const rows = [
    row(1, 1, "user"),
    row(2, 1, "assistant"),
    row(3, 2, "user"),
    row(4, 2, "tool"),
  ];

  expect(isInBetween(rows, 1)).toBe(false);
});

test("only assistant rows are in-between", () => {
  const rows = [row(1, 1, "user"), row(2, 1, "tool")];

  expect(isInBetween(rows, 0)).toBe(false);
  expect(isInBetween(rows, 1)).toBe(false);
});
