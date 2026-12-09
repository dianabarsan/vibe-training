import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { UnauthorizedError } from "./errors";
import { RefusedError } from "./chats";
import {
  deleteEntry,
  getMemory,
  getVersions,
  saveAboutMe,
  splitAgain,
  updateEntry,
  type EntryEdit,
} from "./memory";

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

const blockEntryJson = {
  id: 11,
  key: "goal",
  text: "Half marathon on 12 April, under 1:50",
  date: "2026-04-12 00:00:00",
  approx: false,
};

const chatEntryJson = {
  id: 7,
  key: "easy_target",
  kind: "coach_note",
  text: "Easy pace 6:00/km, app says 6:10",
  reason: "HR falling at the same pace",
  date: "2026-11-20 19:05:42",
  approx: true,
};

const memoryJson = {
  about_me: {
    id: 5,
    text: "Goal: half marathon.",
    created_at: "2026-12-09 10:14:03",
    split_status: "done",
    split_error: "",
    entries: [blockEntryJson, { ...blockEntryJson, id: 12, date: null }],
  },
  chat_entries: [chatEntryJson],
};

test("getMemory turns the JSON into camelCase", async () => {
  fetchMock.mockResolvedValue(jsonResponse(memoryJson));

  await expect(getMemory()).resolves.toEqual({
    aboutMe: {
      id: 5,
      text: "Goal: half marathon.",
      createdAt: "2026-12-09 10:14:03",
      splitStatus: "done",
      splitError: "",
      entries: [
        {
          id: 11,
          key: "goal",
          text: "Half marathon on 12 April, under 1:50",
          date: "2026-04-12 00:00:00",
          approx: false,
        },
        {
          id: 12,
          key: "goal",
          text: "Half marathon on 12 April, under 1:50",
          date: null,
          approx: false,
        },
      ],
    },
    chatEntries: [
      {
        id: 7,
        key: "easy_target",
        kind: "coach_note",
        text: "Easy pace 6:00/km, app says 6:10",
        reason: "HR falling at the same pace",
        date: "2026-11-20 19:05:42",
        approx: true,
      },
    ],
  });
  expect(fetchMock).toHaveBeenCalledWith("/api/memory", {
    credentials: "same-origin",
  });
});

test("getMemory keeps a missing about-me block as null", async () => {
  fetchMock.mockResolvedValue(
    jsonResponse({ about_me: null, chat_entries: [] }),
  );

  await expect(getMemory()).resolves.toEqual({
    aboutMe: null,
    chatEntries: [],
  });
});

test.each([
  ["not an object", "x"],
  ["no chat entries list", { about_me: null }],
  ["about_me of the wrong type", { about_me: 3, chat_entries: [] }],
  [
    "an unknown split status",
    {
      about_me: { ...memoryJson.about_me, split_status: "later" },
      chat_entries: [],
    },
  ],
  [
    "a block entry without a key",
    {
      about_me: {
        ...memoryJson.about_me,
        entries: [{ ...blockEntryJson, key: 3 }],
      },
      chat_entries: [],
    },
  ],
  [
    "a block with no entries list",
    { about_me: { ...memoryJson.about_me, entries: 1 }, chat_entries: [] },
  ],
  [
    "a chat entry of an unknown kind",
    { about_me: null, chat_entries: [{ ...chatEntryJson, kind: "idea" }] },
  ],
  [
    "a chat entry with a numeric date",
    { about_me: null, chat_entries: [{ ...chatEntryJson, date: 5 }] },
  ],
  [
    "a chat entry without approx",
    { about_me: null, chat_entries: [{ ...chatEntryJson, approx: "no" }] },
  ],
])("getMemory rejects %s", async (_name, body) => {
  fetchMock.mockResolvedValue(jsonResponse(body));

  await expect(getMemory()).rejects.toThrow("unexpected response");
});

test("getMemory rejects with UnauthorizedError on a 401", async () => {
  fetchMock.mockResolvedValue(new Response("", { status: 401 }));

  await expect(getMemory()).rejects.toBeInstanceOf(UnauthorizedError);
});

test("getVersions returns the versions in the server's order", async () => {
  fetchMock.mockResolvedValue(
    jsonResponse({
      versions: [
        { id: 5, text: "new", created_at: "2026-12-09 10:14:03" },
        { id: 2, text: "old", created_at: "2026-12-01 08:00:00" },
      ],
    }),
  );

  await expect(getVersions()).resolves.toEqual([
    { id: 5, text: "new", createdAt: "2026-12-09 10:14:03" },
    { id: 2, text: "old", createdAt: "2026-12-01 08:00:00" },
  ]);
  expect(fetchMock).toHaveBeenCalledWith("/api/memory/me/versions", {
    credentials: "same-origin",
  });
});

test.each([
  ["no versions list", {}],
  ["a version without text", { versions: [{ id: 1, created_at: "x" }] }],
])("getVersions rejects %s", async (_name, body) => {
  fetchMock.mockResolvedValue(jsonResponse(body));

  await expect(getVersions()).rejects.toThrow("unexpected response");
});

test("saveAboutMe PUTs the text", async () => {
  fetchMock.mockResolvedValue(new Response(null, { status: 204 }));

  await saveAboutMe("I run.");

  expect(fetchMock).toHaveBeenCalledWith("/api/memory/me", {
    method: "PUT",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ text: "I run." }),
  });
});

test("saveAboutMe rejects on an error status", async () => {
  fetchMock.mockResolvedValue(new Response("", { status: 500 }));

  await expect(saveAboutMe("x")).rejects.toThrow("unexpected status 500");
});

test("splitAgain POSTs to the split route", async () => {
  fetchMock.mockResolvedValue(new Response(null, { status: 204 }));

  await splitAgain();

  expect(fetchMock).toHaveBeenCalledWith("/api/memory/me/split", {
    method: "POST",
    credentials: "same-origin",
  });
});

test("splitAgain rejects on a 409", async () => {
  fetchMock.mockResolvedValue(new Response("", { status: 409 }));

  await expect(splitAgain()).rejects.toThrow("unexpected status 409");
});

const edit: EntryEdit = {
  text: "Easy pace 6:00/km",
  reason: "HR falling",
  date: "2026-11-20",
  approx: false,
  archiveReason: "fixed the pace",
};

test("updateEntry PUTs the decision 24 body", async () => {
  fetchMock.mockResolvedValue(new Response(null, { status: 204 }));

  await updateEntry(7, edit);

  expect(fetchMock).toHaveBeenCalledWith("/api/memory/7", {
    method: "PUT",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      text: "Easy pace 6:00/km",
      reason: "HR falling",
      date: "2026-11-20",
      approx: false,
      archive_reason: "fixed the pace",
    }),
  });
});

test("updateEntry throws RefusedError with the server's message on a 400", async () => {
  fetchMock.mockResolvedValue(
    jsonResponse({ error: "text is longer than 300 characters" }, 400),
  );

  const refused = updateEntry(7, edit);

  await expect(refused).rejects.toBeInstanceOf(RefusedError);
  await expect(refused).rejects.toMatchObject({
    reason: "text is longer than 300 characters",
  });
});

test("updateEntry treats a 400 without a message as a plain error", async () => {
  fetchMock.mockResolvedValue(new Response("nope", { status: 400 }));

  const failed = updateEntry(7, edit);

  await expect(failed).rejects.toThrow("unexpected status 400");
  await expect(failed).rejects.not.toBeInstanceOf(RefusedError);
});

test("updateEntry rejects with UnauthorizedError on a 401", async () => {
  fetchMock.mockResolvedValue(new Response("", { status: 401 }));

  await expect(updateEntry(7, edit)).rejects.toBeInstanceOf(UnauthorizedError);
});

test("deleteEntry sends DELETE", async () => {
  fetchMock.mockResolvedValue(new Response(null, { status: 204 }));

  await deleteEntry(7);

  expect(fetchMock).toHaveBeenCalledWith("/api/memory/7", {
    method: "DELETE",
    credentials: "same-origin",
  });
});

test("deleteEntry rejects on a 404", async () => {
  fetchMock.mockResolvedValue(new Response("", { status: 404 }));

  await expect(deleteEntry(7)).rejects.toThrow("unexpected status 404");
});
