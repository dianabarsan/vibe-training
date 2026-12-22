import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  FetchHistoryError,
  fetchHistory,
  getActivities,
  getSplits,
  getStatus,
  refreshActivity,
  stopSync,
  sync,
  type Status,
} from "./data";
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

const status: Status = {
  state: "throttled",
  retryAt: "2026-12-04T10:30:00Z",
  lastSyncAt: null,
};

test("getStatus returns the status JSON", async () => {
  fetchMock.mockResolvedValue(jsonResponse(status));

  await expect(getStatus()).resolves.toEqual(status);
  expect(fetchMock).toHaveBeenCalledWith("/api/data/sync-status", {
    credentials: "same-origin",
  });
});

test("getStatus rejects on an HTTP error", async () => {
  fetchMock.mockResolvedValue(new Response("", { status: 500 }));

  await expect(getStatus()).rejects.toThrow("unexpected status 500");
});

test.each([
  ["a non-object", "nope"],
  ["an unknown state", { ...status, state: "weird" }],
  ["a bad retryAt", { ...status, retryAt: 5 }],
  ["the removed up_to_date state", { ...status, state: "up_to_date" }],
  ["a bad lastSyncAt", { ...status, lastSyncAt: 5 }],
])("getStatus rejects %s", async (_name, body) => {
  fetchMock.mockResolvedValue(jsonResponse(body));

  await expect(getStatus()).rejects.toThrow("unexpected response");
});

test("getActivities returns the list", async () => {
  const list = [
    {
      id: 7,
      day: "2026-12-03",
      type: "running",
      name: "Morning",
      distanceM: 5000,
      durationS: 1500,
    },
  ];
  fetchMock.mockResolvedValue(jsonResponse(list));

  await expect(getActivities()).resolves.toEqual(list);
  expect(fetchMock).toHaveBeenCalledWith("/api/data/activities", {
    credentials: "same-origin",
  });
});

test.each([
  ["a non-list", {}],
  ["a bad item", [{ id: "x" }]],
])("getActivities rejects %s", async (_name, body) => {
  fetchMock.mockResolvedValue(jsonResponse(body));

  await expect(getActivities()).rejects.toThrow("unexpected response");
});

test("getSplits returns the splits of one activity", async () => {
  const splits = [
    { index: 1, distanceM: 1000, durationS: 300, avgHR: 150, partial: false },
  ];
  fetchMock.mockResolvedValue(jsonResponse(splits));

  await expect(getSplits(7)).resolves.toEqual(splits);
  expect(fetchMock).toHaveBeenCalledWith("/api/data/activities/7/splits", {
    credentials: "same-origin",
  });
});

test("getSplits rejects a bad item", async () => {
  fetchMock.mockResolvedValue(jsonResponse([{ index: 1 }]));

  await expect(getSplits(7)).rejects.toThrow("unexpected response");
});

test("sync posts the trigger", async () => {
  fetchMock.mockResolvedValue(new Response(null, { status: 204 }));

  await sync("refresh");

  expect(fetchMock).toHaveBeenCalledWith("/api/data/sync", {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ trigger: "refresh" }),
  });
});

test("sync rejects on an HTTP error", async () => {
  fetchMock.mockResolvedValue(new Response("", { status: 500 }));

  await expect(sync("timer")).rejects.toThrow("unexpected status 500");
});

test("stopSync posts the stop", async () => {
  fetchMock.mockResolvedValue(new Response(null, { status: 204 }));

  await stopSync();

  expect(fetchMock).toHaveBeenCalledWith("/api/data/sync/stop", {
    method: "POST",
    credentials: "same-origin",
  });
});

test("stopSync rejects on an HTTP error", async () => {
  fetchMock.mockResolvedValue(new Response("", { status: 500 }));

  await expect(stopSync()).rejects.toThrow("unexpected status 500");
});

test("refreshActivity posts the run's refresh", async () => {
  fetchMock.mockResolvedValue(new Response(null, { status: 202 }));

  await refreshActivity(42);

  expect(fetchMock).toHaveBeenCalledWith("/api/data/activities/42/refresh", {
    method: "POST",
    credentials: "same-origin",
  });
});

test("refreshActivity rejects on a refusal", async () => {
  fetchMock.mockResolvedValue(
    new Response(JSON.stringify({ error: "throttled", code: "throttled" }), {
      status: 409,
    }),
  );

  await expect(refreshActivity(42)).rejects.toThrow("throttled");
});

test("refreshActivity: a Garmin refusal with 401 is not a lost session", async () => {
  fetchMock.mockResolvedValue(
    new Response(
      JSON.stringify({ error: "Garmin key rejected", code: "key_rejected" }),
      { status: 401 },
    ),
  );

  const error: unknown = await refreshActivity(42).catch((e: unknown) => e);

  expect(error).not.toBeInstanceOf(UnauthorizedError);
  expect(error).toHaveProperty("message", "Garmin key rejected");
});

test("refreshActivity: a 401 without a code is a lost session", async () => {
  fetchMock.mockResolvedValue(
    new Response(JSON.stringify({ error: "not logged in" }), { status: 401 }),
  );

  await expect(refreshActivity(42)).rejects.toBeInstanceOf(UnauthorizedError);
});

test("getStatus accepts the permissions_error state", async () => {
  fetchMock.mockResolvedValue(
    jsonResponse({ ...status, state: "permissions_error" }),
  );

  await expect(getStatus()).resolves.toHaveProperty(
    "state",
    "permissions_error",
  );
});

test("fetchHistory posts from and resume", async () => {
  fetchMock.mockResolvedValue(new Response(null, { status: 202 }));

  await fetchHistory("2026-01-01", false);

  expect(fetchMock).toHaveBeenCalledWith("/api/data/fetch-history", {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ from: "2026-01-01", resume: false }),
  });
});

test.each([
  [409, "history_running"],
  [409, "sync_queued"],
  [401, "key_rejected"],
  [401, "not_connected"],
  [403, "permissions_error"],
  [400, "bad_date"],
] as const)(
  "fetchHistory turns a %d %s into a FetchHistoryError",
  async (code, errorCode) => {
    fetchMock.mockResolvedValue(
      jsonResponse({ error: "server says no", code: errorCode }, code),
    );

    const error = await fetchHistory("", true).catch((e: unknown) => e);

    expect(error).toBeInstanceOf(FetchHistoryError);
    expect(error).toHaveProperty("message", "server says no");
    expect(error).toHaveProperty("code", errorCode);
  },
);

test("fetchHistory treats a 401 without a known code as a lost session", async () => {
  fetchMock.mockResolvedValue(jsonResponse({ error: "not logged in" }, 401));

  await expect(fetchHistory("", true)).rejects.toBeInstanceOf(
    UnauthorizedError,
  );
});

test.each([
  ["a 400 without a code", jsonResponse({ error: "bad request" }, 400)],
  [
    "a 409 with an unknown code",
    jsonResponse({ error: "x", code: "odd" }, 409),
  ],
  ["a 409 without JSON", new Response("oops", { status: 409 })],
])("fetchHistory rejects %s as unexpected", async (_name, response) => {
  fetchMock.mockResolvedValue(response);

  const error = await fetchHistory("2026-01-01", false).catch(
    (e: unknown) => e,
  );

  expect(error).not.toBeInstanceOf(FetchHistoryError);
  expect(error).toHaveProperty(
    "message",
    expect.stringContaining("unexpected status"),
  );
});

test.each([
  ["getStatus", () => getStatus()],
  ["getActivities", () => getActivities()],
  ["getSplits", () => getSplits(7)],
  ["sync", () => sync("timer")],
  ["stopSync", () => stopSync()],
])("%s throws UnauthorizedError on 401", async (_name, call) => {
  fetchMock.mockResolvedValue(new Response("", { status: 401 }));

  await expect(call()).rejects.toBeInstanceOf(UnauthorizedError);
});
