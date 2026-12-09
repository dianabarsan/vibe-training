import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  chatStreamUrl,
  getChat,
  getChats,
  isLlmConnected,
  parseRow,
  parseTurn,
  RefusedError,
  sendMessage,
  startChat,
  type Row,
} from "./chats";
import { UnauthorizedError } from "./errors";

const fetchMock = vi.fn<typeof fetch>();

beforeEach(() => {
  vi.stubGlobal("fetch", fetchMock);
});

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status });
}

const chatJson = {
  id: 7,
  title: "How was my sleep?",
  started_at: "2026-12-08T09:00:00Z",
  last_message_at: "2026-12-08T09:05:00Z",
};

const chat = {
  id: 7,
  title: "How was my sleep?",
  startedAt: "2026-12-08T09:00:00Z",
  lastMessageAt: "2026-12-08T09:05:00Z",
};

const userRowJson = {
  id: 11,
  seq: 1,
  turn: 1,
  role: "user",
  created_at: "2026-12-08T09:00:00Z",
  content: "How was my sleep?",
  is_error: false,
  data_fresh: true,
};

const toolRowJson = {
  id: 12,
  seq: 2,
  turn: 1,
  role: "tool",
  created_at: "2026-12-08T09:00:01Z",
  tool_name: "get_sleep",
  tool_args: JSON.stringify({ from: "2026-12-01", to: "2026-12-08" }),
  is_error: true,
  error_message: "from is after to",
  data_fresh: false,
};

const userRow: Row = {
  id: 11,
  seq: 1,
  turn: 1,
  role: "user",
  createdAt: "2026-12-08T09:00:00Z",
  content: "How was my sleep?",
  toolName: "",
  toolArgs: "",
  isError: false,
  errorMessage: "",
  dataFresh: true,
};

const toolRow: Row = {
  id: 12,
  seq: 2,
  turn: 1,
  role: "tool",
  createdAt: "2026-12-08T09:00:01Z",
  content: "",
  toolName: "get_sleep",
  toolArgs: JSON.stringify({ from: "2026-12-01", to: "2026-12-08" }),
  isError: true,
  errorMessage: "from is after to",
  dataFresh: false,
};

test("getChats returns the list in the server's order", async () => {
  const older = {
    ...chatJson,
    id: 3,
  };
  fetchMock.mockResolvedValue(jsonResponse([chatJson, older]));

  await expect(getChats()).resolves.toEqual([
    chat,
    {
      ...chat,
      id: 3,
    },
  ]);
  expect(fetchMock).toHaveBeenCalledWith("/api/chats", {
    credentials: "same-origin",
  });
});

test.each([
  ["a non-list", { chats: [] }],
  ["a missing title", [{ ...chatJson, title: undefined }]],
  ["a bad id", [{ ...chatJson, id: "7" }]],
])("getChats rejects %s", async (_name, body) => {
  fetchMock.mockResolvedValue(jsonResponse(body));

  await expect(getChats()).rejects.toThrow("unexpected response");
});

test("getChats throws UnauthorizedError on 401", async () => {
  fetchMock.mockResolvedValue(new Response("", { status: 401 }));

  await expect(getChats()).rejects.toBeInstanceOf(UnauthorizedError);
});

test("getChat returns the chat with its rows and turn state", async () => {
  fetchMock.mockResolvedValue(
    jsonResponse({
      ...chatJson,
      rows: [userRowJson, toolRowJson],
      turn_running: true,
    }),
  );

  await expect(getChat(7)).resolves.toEqual({
    ...chat,
    rows: [userRow, toolRow],
    turnRunning: true,
  });
  expect(fetchMock).toHaveBeenCalledWith("/api/chats/7", {
    credentials: "same-origin",
  });
});

test.each([
  ["missing rows", { ...chatJson, turn_running: false }],
  ["a bad row", { ...chatJson, rows: [{ id: 1 }], turn_running: false }],
  ["a missing turn state", { ...chatJson, rows: [] }],
])("getChat rejects %s", async (_name, body) => {
  fetchMock.mockResolvedValue(jsonResponse(body));

  await expect(getChat(7)).rejects.toThrow("unexpected response");
});

test.each([true, false])("isLlmConnected returns %s", async (connected) => {
  fetchMock.mockResolvedValue(jsonResponse({ llm_connected: connected }));

  await expect(isLlmConnected()).resolves.toBe(connected);
  expect(fetchMock).toHaveBeenCalledWith("/api/chats/status", {
    credentials: "same-origin",
  });
});

test("isLlmConnected rejects a bad answer", async () => {
  fetchMock.mockResolvedValue(jsonResponse({ llm_connected: "yes" }));

  await expect(isLlmConnected()).rejects.toThrow("unexpected response");
});

test("startChat posts the text and returns the new chat", async () => {
  fetchMock.mockResolvedValue(jsonResponse(chatJson, 201));

  await expect(startChat("How was my sleep?")).resolves.toEqual(chat);
  expect(fetchMock).toHaveBeenCalledWith("/api/chats", {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ text: "How was my sleep?" }),
  });
});

test("startChat rejects a bad answer", async () => {
  fetchMock.mockResolvedValue(jsonResponse({ id: 7 }, 201));

  await expect(startChat("hi")).rejects.toThrow("unexpected response");
});

test("sendMessage posts the text to the chat", async () => {
  fetchMock.mockResolvedValue(new Response(null, { status: 202 }));

  await expect(sendMessage(7, "And yesterday?")).resolves.toBeUndefined();
  expect(fetchMock).toHaveBeenCalledWith("/api/chats/7/messages", {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ text: "And yesterday?" }),
  });
});

test.each([400, 503])(
  "a send refused with %s carries the server's reason",
  async (status) => {
    fetchMock.mockResolvedValue(
      jsonResponse({ error: "LLM not connected: set LLM_API_KEY" }, status),
    );

    const refused = sendMessage(7, "hi");

    await expect(refused).rejects.toBeInstanceOf(RefusedError);
    await expect(refused).rejects.toHaveProperty(
      "reason",
      "LLM not connected: set LLM_API_KEY",
    );
  },
);

test("a refused send without a readable reason is a plain error", async () => {
  fetchMock.mockResolvedValue(new Response("nope", { status: 400 }));

  const refused = startChat("hi");

  await expect(refused).rejects.toThrow("unexpected status 400");
  await expect(refused).rejects.not.toBeInstanceOf(RefusedError);
});

test("a send failing with 500 is a plain error", async () => {
  fetchMock.mockResolvedValue(jsonResponse({ error: "internal error" }, 500));

  const failed = sendMessage(7, "hi");

  await expect(failed).rejects.toThrow("unexpected status 500");
  await expect(failed).rejects.not.toBeInstanceOf(RefusedError);
});

test("a send answered 401 throws UnauthorizedError", async () => {
  fetchMock.mockResolvedValue(new Response("", { status: 401 }));

  await expect(sendMessage(7, "hi")).rejects.toBeInstanceOf(UnauthorizedError);
});

test("chatStreamUrl asks for the rows after a seq", () => {
  expect(chatStreamUrl(7, 12)).toBe("/api/chats/7/stream?after=12");
});

test("parseRow reads a row event", () => {
  expect(parseRow(JSON.stringify(userRowJson))).toEqual(userRow);
  expect(parseRow(JSON.stringify(toolRowJson))).toEqual(toolRow);
});

test.each([
  ["not JSON", "{"],
  ["an unknown role", JSON.stringify({ ...userRowJson, role: "system" })],
  ["a bad seq", JSON.stringify({ ...userRowJson, seq: "1" })],
  ["bad content", JSON.stringify({ ...userRowJson, content: 5 })],
  ["a bad flag", JSON.stringify({ ...userRowJson, data_fresh: "yes" })],
])("parseRow refuses %s", (_name, data) => {
  expect(parseRow(data)).toBeNull();
});

test.each([true, false])("parseTurn reads running %s", (running) => {
  expect(parseTurn(JSON.stringify({ running }))).toBe(running);
});

test.each([
  ["not JSON", "}"],
  ["a bad value", '{"running": "yes"}'],
])("parseTurn refuses %s", (_name, data) => {
  expect(parseTurn(data)).toBeNull();
});
