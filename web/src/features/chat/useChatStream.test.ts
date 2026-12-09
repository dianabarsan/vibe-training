import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { Row } from "../../api/chats";
import { FakeEventSource } from "./fakeEventSource";
import { testRow } from "./testRows";
import { useChatStream } from "./useChatStream";

beforeEach(() => {
  FakeEventSource.opened = [];
  vi.stubGlobal("EventSource", FakeEventSource);
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

function rowJson(seq: number): string {
  return JSON.stringify({
    id: seq,
    seq,
    turn: 1,
    role: "assistant",
    created_at: "2026-12-08T09:00:00Z",
    content: `reply ${seq}`,
    is_error: false,
    data_fresh: true,
  });
}

function seqs(rows: Row[]): number[] {
  return rows.map((row) => row.seq);
}

function renderStream(
  chatId: number | null,
  initialRows: Row[] = [],
  initialRunning = false,
) {
  return renderHook(
    ({ id }) => useChatStream(id, initialRows, initialRunning),
    { initialProps: { id: chatId } },
  );
}

test("opens the stream after the last seq it was given", () => {
  renderStream(4, [testRow({ seq: 1 }), testRow({ seq: 3 })]);

  expect(FakeEventSource.last().url).toBe("/api/chats/4/stream?after=3");
});

test("opens nothing for a chat not created yet", () => {
  renderStream(null);

  expect(FakeEventSource.opened).toEqual([]);
});

test("opens the stream from seq 0 once the chat exists", () => {
  const { rerender } = renderStream(null);

  rerender({ id: 9 });

  expect(FakeEventSource.last().url).toBe("/api/chats/9/stream?after=0");
});

test("appends rows by seq without duplicates", () => {
  const { result } = renderStream(4, [testRow({ seq: 1 })]);
  const source = FakeEventSource.last();

  act(() => {
    source.emit("row", rowJson(3));
    source.emit("row", rowJson(2));
    source.emit("row", rowJson(3));
    source.emit("row", rowJson(1));
  });

  expect(seqs(result.current.rows)).toEqual([1, 2, 3]);
  expect(result.current.rows[2]?.content).toBe("reply 3");
});

test("a reopened stream asks only for rows after the last seq it has", () => {
  const { rerender } = renderStream(4, [testRow({ seq: 1 })]);
  act(() => FakeEventSource.last().emit("row", rowJson(2)));

  rerender({ id: 5 });
  rerender({ id: 4 });

  expect(FakeEventSource.last().url).toBe("/api/chats/4/stream?after=2");
});

test("turn events set whether a turn runs", () => {
  const { result } = renderStream(4, [], true);
  const source = FakeEventSource.last();
  expect(result.current.isTurnRunning).toBe(true);

  act(() => source.emit("turn", '{"running": false}'));
  expect(result.current.isTurnRunning).toBe(false);

  act(() => source.emit("turn", '{"running": true}'));
  expect(result.current.isTurnRunning).toBe(true);
});

test("a stream error is logged to the console", () => {
  const consoleError = vi.spyOn(console, "error").mockImplementation(() => {});
  renderStream(4);

  act(() => FakeEventSource.last().emit("error"));

  expect(consoleError).toHaveBeenCalledOnce();
});

test.each([
  ["row", "not json"],
  ["turn", '{"running": "yes"}'],
])("a bad %s event is logged and ignored", (type, data) => {
  const consoleError = vi.spyOn(console, "error").mockImplementation(() => {});
  const { result } = renderStream(4);

  act(() => FakeEventSource.last().emit(type, data));

  expect(consoleError).toHaveBeenCalledOnce();
  expect(result.current.rows).toEqual([]);
  expect(result.current.isTurnRunning).toBe(false);
});

test("closes the stream on unmount", () => {
  const { unmount } = renderStream(4);

  unmount();

  expect(FakeEventSource.last().isClosed).toBe(true);
});
