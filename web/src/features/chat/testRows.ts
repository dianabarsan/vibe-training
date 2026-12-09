import type { Row } from "../../api/chats";

/** A row for tests: a fresh, error-free user row unless overrides say else. */
export function testRow(overrides: Partial<Row> = {}): Row {
  return {
    id: 1,
    seq: 1,
    turn: 1,
    role: "user",
    createdAt: "2026-12-08T09:00:00Z",
    content: "",
    toolName: "",
    toolArgs: "",
    isError: false,
    errorMessage: "",
    dataFresh: true,
    ...overrides,
  };
}
