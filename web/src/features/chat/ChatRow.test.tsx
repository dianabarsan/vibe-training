import { render, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import type { Row } from "../../api/chats";
import { ChatRow } from "./ChatRow";
import { testRow } from "./testRows";

function renderRow(row: Row, isInBetween = false) {
  return render(
    <ul>
      <ChatRow row={row} isInBetween={isInBetween} />
    </ul>,
  );
}

test("a user row shows its text as typed", () => {
  renderRow(testRow({ role: "user", content: "How did I **sleep**?" }));

  expect(screen.getByText("How did I **sleep**?")).toBeVisible();
});

test("a reply renders Markdown tables", () => {
  const { container } = renderRow(
    testRow({
      role: "assistant",
      content: "| Night | Score |\n| --- | --- |\n| Mon | 81 |",
    }),
  );

  expect(container.querySelector("table")).not.toBeNull();
  expect(screen.getByRole("cell", { name: "81" })).toBeVisible();
});

test("a reply shows raw HTML as text, never as an element", () => {
  const { container } = renderRow(
    testRow({
      role: "assistant",
      content: "Hi <script>alert(1)</script>",
    }),
  );

  expect(container.querySelector("script")).toBeNull();
  expect(container).toHaveTextContent("<script>alert(1)</script>");
});

test("a tool row shows the action line", () => {
  renderRow(
    testRow({
      role: "tool",
      toolName: "get_activity",
      toolArgs: JSON.stringify({ id: 123, full: true }),
    }),
  );

  expect(screen.getByText("get_activity 123 (full)")).toBeVisible();
});

test("in-between text is a side note, not a reply", () => {
  renderRow(testRow({ role: "assistant", content: "Let me **check**." }), true);

  // <small> is HTML's side comment; the page styles it grey (decision 5).
  expect(screen.getByText("Let me **check**.").tagName).toBe("SMALL");
});

test("a failed model call shows the error message", () => {
  renderRow(
    testRow({
      role: "assistant",
      isError: true,
      errorMessage: "provider answered 500",
    }),
  );

  expect(screen.getByText(/provider answered 500/)).toBeVisible();
});

test("a failed tool row shows the action line and the error", () => {
  renderRow(
    testRow({
      role: "tool",
      toolName: "get_sleep",
      toolArgs: JSON.stringify({ from: "2026-12-01", to: "2026-12-08" }),
      isError: true,
      errorMessage: "range over 366 days",
    }),
  );

  expect(screen.getByRole("listitem")).toHaveTextContent(
    /get_sleep 2026-12-01 – 2026-12-08.*range over 366 days/,
  );
});

test("a failed remember row does not claim the entry was saved", () => {
  renderRow(
    testRow({
      role: "tool",
      toolName: "remember",
      toolArgs: JSON.stringify({ key: "easy_target", text: "Easy pace" }),
      isError: true,
      errorMessage: "text is empty",
    }),
  );

  const row = screen.getByRole("listitem");
  expect(row).toHaveTextContent(/remember.*text is empty/);
  expect(row).not.toHaveTextContent("Saved");
});

test("a row saved without fresh data carries a stale mark", () => {
  renderRow(testRow({ role: "user", content: "Hi", dataFresh: false }));

  expect(screen.getByText(oldDataMark)).toBeVisible();
});

test("a row saved with fresh data has no stale mark", () => {
  renderRow(testRow({ role: "user", content: "Hi" }));

  expect(screen.queryByText(oldDataMark)).not.toBeInTheDocument();
});

const oldDataMark = /old data/;

test("an assistant row with only tool calls draws nothing", () => {
  renderRow(testRow({ role: "assistant", content: "", dataFresh: false }));

  expect(screen.queryByRole("listitem")).not.toBeInTheDocument();
  expect(screen.queryByText(oldDataMark)).not.toBeInTheDocument();
});
