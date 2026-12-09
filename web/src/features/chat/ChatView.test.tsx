import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  getChat,
  isLlmConnected,
  sendMessage,
  startChat,
  type ChatDetail,
} from "../../api/chats";
import { getStatus, stopSync, type Status } from "../../api/data";
import { UnauthorizedError } from "../../api/errors";
import { createQueryClient } from "../../queryClient";
import { ChatView } from "./ChatView";
import { FakeEventSource } from "./fakeEventSource";
import { testRow } from "./testRows";

vi.mock("../../api/data");
// The stream helpers stay real: the view reads events through them.
vi.mock("../../api/chats", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/chats")>()),
  getChat: vi.fn(),
  isLlmConnected: vi.fn(),
  sendMessage: vi.fn(),
  startChat: vi.fn(),
}));

beforeEach(() => {
  FakeEventSource.opened = [];
  vi.stubGlobal("EventSource", FakeEventSource);
  vi.mocked(isLlmConnected).mockResolvedValue(true);
  givenSyncState("up_to_date");
});

afterEach(() => {
  vi.resetAllMocks();
  vi.unstubAllGlobals();
});

const summary = {
  id: 7,
  title: "How did I sleep?",
  startedAt: "2026-12-08T09:00:00Z",
  lastMessageAt: "2026-12-08T09:00:00Z",
};

function givenSyncState(state: Status["state"], retryAt: string | null = null) {
  vi.mocked(getStatus).mockResolvedValue({
    state,
    retryAt,
    lastSyncAt: null,
    skippedItems: 0,
    unavailable: [],
    counts: {},
    health: {},
    splits: { done: 0, total: 0 },
    historyFrom: "",
  });
}

function givenChat(overrides: Partial<ChatDetail> = {}) {
  vi.mocked(getChat).mockResolvedValue({
    ...summary,
    rows: [testRow({ seq: 1, content: "Sleep last week?" })],
    turnRunning: false,
    ...overrides,
  });
}

function renderView(
  chatId: number | null,
  client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  }),
) {
  render(
    <QueryClientProvider client={client}>
      <ChatView chatId={chatId} />
    </QueryClientProvider>,
  );
}

async function send(text: string) {
  await userEvent.type(screen.getByRole("textbox", { name: "Message" }), text);
  await userEvent.click(screen.getByRole("button", { name: "Send" }));
}

function sendButton() {
  return screen.getByRole("button", { name: "Send" });
}

test("the first send creates the chat, then opens its stream", async () => {
  vi.mocked(startChat).mockResolvedValue(summary);
  renderView(null);

  await send("How did I sleep?");

  expect(startChat).toHaveBeenCalledWith("How did I sleep?");
  expect(FakeEventSource.last().url).toBe("/api/chats/7/stream?after=0");
});

test("later sends add messages to the created chat", async () => {
  vi.mocked(startChat).mockResolvedValue(summary);
  vi.mocked(sendMessage).mockResolvedValue();
  renderView(null);
  await send("How did I sleep?");

  await send("And yesterday?");

  expect(startChat).toHaveBeenCalledOnce();
  expect(sendMessage).toHaveBeenCalledWith(7, "And yesterday?");
});

test("a blank chat opens no stream", async () => {
  renderView(null);

  expect(await screen.findByRole("button", { name: "Send" })).toBeVisible();
  expect(FakeEventSource.opened).toEqual([]);
});

test("a saved chat shows its rows and follows the stream after them", async () => {
  givenChat();
  renderView(7);

  expect(await screen.findByText("Sleep last week?")).toBeVisible();
  expect(getChat).toHaveBeenCalledWith(7);
  expect(FakeEventSource.last().url).toBe("/api/chats/7/stream?after=1");
});

test("a failed background refetch keeps the open chat", async () => {
  givenChat();
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  renderView(7, client);
  await screen.findByText("Sleep last week?");
  const stream = FakeEventSource.last();

  vi.mocked(getChat).mockRejectedValue(new Error("offline"));
  await act(() => client.invalidateQueries());

  expect(screen.getByText("Sleep last week?")).toBeVisible();
  expect(FakeEventSource.last()).toBe(stream);
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

test("rows from the stream appear", async () => {
  givenChat();
  renderView(7);
  await screen.findByText("Sleep last week?");

  act(() =>
    FakeEventSource.last().emit(
      "row",
      JSON.stringify({
        id: 2,
        seq: 2,
        turn: 1,
        role: "assistant",
        created_at: "2026-12-08T09:00:05Z",
        content: "You slept 7 hours.",
        is_error: false,
        data_fresh: true,
      }),
    ),
  );

  expect(screen.getByText("You slept 7 hours.")).toBeVisible();
});

test("sends to a saved chat add messages to it", async () => {
  givenChat();
  vi.mocked(sendMessage).mockResolvedValue();
  renderView(7);
  await screen.findByText("Sleep last week?");

  await send("Thanks");

  expect(sendMessage).toHaveBeenCalledWith(7, "Thanks");
  expect(startChat).not.toHaveBeenCalled();
});

test("a 401 on send ends the session", async () => {
  vi.mocked(startChat).mockRejectedValue(new UnauthorizedError("/api/chats"));
  const onUnauthorized = vi.fn();
  renderView(null, createQueryClient(onUnauthorized));

  await send("Hi");

  expect(onUnauthorized).toHaveBeenCalledOnce();
});

test("the Thinking… status stays mounted so changes are announced", async () => {
  givenChat();
  renderView(7);
  await screen.findByText("Sleep last week?");
  const status = screen.getByRole("status");
  expect(status).toHaveTextContent("");

  act(() => FakeEventSource.last().emit("turn", '{"running": true}'));

  expect(screen.getByRole("status")).toBe(status);
  expect(status).toHaveTextContent("Thinking…");
});

test("Thinking… shows while a turn runs, and the box stays usable", async () => {
  givenChat({ turnRunning: true });
  renderView(7);

  expect(await screen.findByText("Thinking…")).toBeVisible();
  expect(screen.getByRole("textbox", { name: "Message" })).toBeEnabled();
  await userEvent.type(screen.getByRole("textbox", { name: "Message" }), "x");
  expect(sendButton()).toBeEnabled();

  act(() => FakeEventSource.last().emit("turn", '{"running": false}'));
  expect(screen.queryByText("Thinking…")).not.toBeInTheDocument();
});

test("Thinking… shows when a turn event says one started", async () => {
  givenChat();
  renderView(7);
  await screen.findByText("Sleep last week?");
  expect(screen.queryByText("Thinking…")).not.toBeInTheDocument();

  act(() => FakeEventSource.last().emit("turn", '{"running": true}'));

  expect(screen.getByText("Thinking…")).toBeVisible();
});

test("shows loading until the chat arrives", () => {
  vi.mocked(getChat).mockReturnValue(new Promise(() => {}));
  renderView(7);

  expect(screen.getByText("Loading…")).toBeVisible();
});

test("a chat that fails to load says so", async () => {
  vi.mocked(getChat).mockRejectedValue(new Error("500"));
  renderView(7);

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Couldn't load this chat",
  );
});

test("while a sync runs, Send is off and the sync line shows", async () => {
  givenSyncState("syncing");
  renderView(null);

  expect(await screen.findByText("Syncing…")).toBeVisible();
  await userEvent.type(screen.getByRole("textbox", { name: "Message" }), "Hi");
  expect(sendButton()).toBeDisabled();
});

test("while Garmin throttles, the line shows the retry time", async () => {
  givenSyncState("throttled", new Date(2026, 11, 8, 14, 32).toISOString());
  renderView(null);

  expect(
    await screen.findByText("Garmin is throttling, retrying 14:32"),
  ).toBeVisible();
  expect(sendButton()).toBeDisabled();
});

test("throttled without a retry time still blocks Send", async () => {
  givenSyncState("throttled");
  renderView(null);

  expect(
    await screen.findByRole("button", { name: "Stop sync and use old data" }),
  ).toBeVisible();
  expect(sendButton()).toBeDisabled();
});

test("Stop sync and use old data stops the sync", async () => {
  givenSyncState("syncing");
  vi.mocked(stopSync).mockResolvedValue();
  renderView(null);

  await userEvent.click(
    await screen.findByRole("button", { name: "Stop sync and use old data" }),
  );

  expect(stopSync).toHaveBeenCalledOnce();
});

test("a failed stop says so", async () => {
  givenSyncState("syncing");
  vi.mocked(stopSync).mockRejectedValue(new Error("500"));
  renderView(null);

  await userEvent.click(
    await screen.findByRole("button", { name: "Stop sync and use old data" }),
  );

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Couldn't stop the sync",
  );
});

test("with the sync done there is no sync line and Send works", async () => {
  renderView(null);
  await userEvent.type(screen.getByRole("textbox", { name: "Message" }), "Hi");

  expect(sendButton()).toBeEnabled();
  expect(screen.queryByText("Syncing…")).not.toBeInTheDocument();
  expect(
    screen.queryByRole("button", { name: "Stop sync and use old data" }),
  ).not.toBeInTheDocument();
});

test("without an LLM key the notice shows and the box is off", async () => {
  vi.mocked(isLlmConnected).mockResolvedValue(false);
  renderView(null);

  expect(
    await screen.findByText("LLM not connected: set LLM_API_KEY"),
  ).toBeVisible();
  expect(screen.getByRole("textbox", { name: "Message" })).toBeDisabled();
  expect(sendButton()).toBeDisabled();
});
