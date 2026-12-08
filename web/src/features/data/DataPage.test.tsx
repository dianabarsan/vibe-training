import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { UnauthorizedError } from "../../api/errors";
import { createQueryClient } from "../../queryClient";
import { useSyncTimer } from "../sync/useSyncTimer";
import {
  getActivities,
  sync,
  getSplits,
  getStatus,
  type Activity,
  type Split,
  type Status,
} from "../../api/data";
import { DataPage } from "./DataPage";

vi.mock("../../api/data");

afterEach(() => {
  vi.resetAllMocks();
  vi.useRealTimers();
});

const pollSyncingMs = 2000;
const pollIdleMs = 5000;

function makeStatus(overrides: Partial<Status> = {}): Status {
  return {
    state: "up_to_date",
    retryAt: null,
    lastSyncAt: null,
    skippedItems: 0,
    unavailable: [],
    counts: {},
    health: {},
    splits: { done: 0, total: 0 },
    historyFrom: "",
    ...overrides,
  };
}

const run: Activity = {
  id: 7,
  day: "2026-12-03",
  type: "running",
  name: "Morning run",
  distanceM: 5000,
  durationS: 1500,
};

const strength: Activity = {
  id: 8,
  day: "2026-12-02",
  type: "strength_training",
  name: "Leg day",
  distanceM: 0,
  durationS: 3725,
};

function renderPage(
  onBack = vi.fn(),
  onSync = vi.fn().mockResolvedValue(undefined),
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const view = render(
    <QueryClientProvider client={client}>
      <DataPage onBack={onBack} onSync={onSync} />
    </QueryClientProvider>,
  );
  return { ...view, onBack, onSync };
}

function givenData(status: Partial<Status> = {}, activities: Activity[] = []) {
  vi.mocked(getStatus).mockResolvedValue(makeStatus(status));
  vi.mocked(getActivities).mockResolvedValue(activities);
}

test("shows loading until the status arrives", () => {
  vi.mocked(getStatus).mockReturnValue(new Promise(() => {}));
  vi.mocked(getActivities).mockReturnValue(new Promise(() => {}));
  renderPage();

  expect(screen.getByText("Loading…")).toBeInTheDocument();
});

test.each([
  ["not_connected", "Garmin: not connected (add GARMIN_API_KEY)"],
  ["key_rejected", "Garmin rejected the key"],
  ["syncing", "Syncing…"],
  ["up_to_date", "Up to date"],
  ["idle", "Waiting for the next sync"],
] as const)("shows the %s state", async (state, text) => {
  givenData({ state });
  renderPage();

  expect(await screen.findByRole("status")).toHaveTextContent(text);
});

test("shows the local retry time while throttled", async () => {
  const retryAt = new Date(2026, 11, 4, 14, 5).toISOString();
  givenData({ state: "throttled", retryAt });
  renderPage();

  expect(await screen.findByRole("status")).toHaveTextContent(
    "Throttled by Garmin, retrying at 14:05",
  );
});

test("shows how long ago the last sync was", async () => {
  const lastSyncAt = new Date(Date.now() - 7 * 60_000).toISOString();
  givenData({ lastSyncAt });
  renderPage();

  expect(await screen.findByText("Last sync 7 min ago")).toBeVisible();
  // The age changes every minute, so it stays out of the live region.
  expect(screen.getByRole("status")).not.toHaveTextContent("Last sync");
});

test("shows the skipped and unavailable lines only when relevant", async () => {
  givenData({ skippedItems: 3, unavailable: ["sleep", "hrv"] });
  const { unmount } = renderPage();

  expect(await screen.findByText("3 items couldn't be fetched")).toBeVisible();
  expect(
    screen.getByText("Not available from Garmin: sleep, hrv"),
  ).toBeVisible();
  unmount();

  givenData();
  renderPage();
  expect(await screen.findByText("Up to date")).toBeVisible();
  expect(screen.queryByText(/couldn't be fetched/)).not.toBeInTheDocument();
  expect(screen.queryByText(/Not available/)).not.toBeInTheDocument();
});

test("uses the singular for one skipped item", async () => {
  givenData({ skippedItems: 1 });
  renderPage();

  expect(await screen.findByText("1 item couldn't be fetched")).toBeVisible();
});

test("shows the backfill progress", async () => {
  givenData({ splits: { done: 2, total: 5 } });
  renderPage();

  const bar = await screen.findByRole("progressbar", { name: "Runs split" });
  expect(bar).toHaveAttribute("value", "2");
  expect(bar).toHaveAttribute("max", "5");
  expect(screen.getByText("2 / 5 runs split")).toBeVisible();
});

test("hides the progress bar when there are no runs", async () => {
  givenData();
  renderPage();

  await screen.findByText("Up to date");
  expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
});

test("shows counts per type and health kind and the history start", async () => {
  givenData({
    counts: { running: 12, strength_training: 4 },
    health: { daily: 30, sleep: 29, hrv: 28, vo2max: 5, other: 1 },
    historyFrom: "2026-01-02",
  });
  renderPage();

  const counts = await screen.findByRole("list", { name: "Activities stored" });
  expect(within(counts).getByText("running: 12")).toBeVisible();
  expect(within(counts).getByText("strength training: 4")).toBeVisible();
  const health = screen.getByRole("list", { name: "Health days stored" });
  expect(within(health).getByText("Daily summaries: 30")).toBeVisible();
  expect(within(health).getByText("Sleep: 29")).toBeVisible();
  expect(within(health).getByText("HRV: 28")).toBeVisible();
  expect(within(health).getByText("VO2 max: 5")).toBeVisible();
  expect(within(health).getByText("other: 1")).toBeVisible();
  expect(screen.getByText("History from: 2026-01-02")).toBeVisible();
});

test("omits the history line when nothing is stored", async () => {
  givenData();
  renderPage();

  await screen.findByText("Up to date");
  expect(screen.queryByText(/History from/)).not.toBeInTheDocument();
});

test("lists the latest activities", async () => {
  givenData({}, [run, strength]);
  renderPage();

  const runButton = await screen.findByRole("button", { name: /Morning run/ });
  expect(runButton).toHaveTextContent("2026-12-03");
  expect(runButton).toHaveTextContent("5.00 km");
  expect(runButton).toHaveTextContent("25:00");
  const strengthRow = screen.getByText(/Leg day/).closest("li");
  expect(strengthRow).toHaveTextContent("1:02:05");
  expect(screen.queryByRole("button", { name: /Leg day/ })).toBeNull();
});

test("says so when there are no activities", async () => {
  givenData();
  renderPage();

  expect(await screen.findByText("No activities yet")).toBeVisible();
});

test("shows an alert when the activities can't be loaded", async () => {
  vi.mocked(getStatus).mockResolvedValue(makeStatus());
  vi.mocked(getActivities).mockRejectedValue(new Error("boom"));
  renderPage();

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Couldn't load the activities",
  );
});

test("shows an alert when the status can't be loaded", async () => {
  vi.mocked(getStatus).mockRejectedValue(new Error("boom"));
  vi.mocked(getActivities).mockResolvedValue([]);
  renderPage();

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Couldn't load the Garmin status",
  );
});

test("expanding a run shows its computed splits", async () => {
  const splits: Split[] = [
    { index: 1, distanceM: 1000, durationS: 300, avgHR: 150.4, partial: false },
    { index: 2, distanceM: 500, durationS: 160, avgHR: 0, partial: true },
  ];
  givenData({}, [run]);
  vi.mocked(getSplits).mockResolvedValue(splits);
  renderPage();
  const user = userEvent.setup();

  const button = await screen.findByRole("button", { name: /Morning run/ });
  expect(button).toHaveAttribute("aria-expanded", "false");
  expect(getSplits).not.toHaveBeenCalled();
  await user.click(button);

  expect(button).toHaveAttribute("aria-expanded", "true");
  expect(getSplits).toHaveBeenCalledWith(7);
  const table = await screen.findByRole("table", { name: "Computed splits" });
  const rows = within(table).getAllByRole("row");
  expect(
    within(rows[1]!)
      .getAllByRole("cell")
      .map((c) => c.textContent),
  ).toEqual(["1", "1.00 km", "5:00", "5:00 /km", "150"]);
  expect(
    within(rows[2]!)
      .getAllByRole("cell")
      .map((c) => c.textContent),
  ).toEqual(["2 (partial)", "0.50 km", "2:40", "5:20 /km", "–"]);

  await user.click(button);
  expect(screen.queryByRole("table")).not.toBeInTheDocument();
});

test("an expanded run without splits says so", async () => {
  givenData({}, [run]);
  vi.mocked(getSplits).mockResolvedValue([]);
  renderPage();

  await userEvent.click(
    await screen.findByRole("button", { name: /Morning run/ }),
  );

  expect(await screen.findByText("No splits yet")).toBeVisible();
});

test("shows loading and an alert for the splits", async () => {
  givenData({}, [run]);
  const pending = Promise.withResolvers<Split[]>();
  vi.mocked(getSplits).mockReturnValue(pending.promise);
  renderPage();

  await userEvent.click(
    await screen.findByRole("button", { name: /Morning run/ }),
  );
  expect(screen.getByText("Loading splits…")).toBeVisible();

  pending.reject(new Error("boom"));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Couldn't load the splits",
  );
});

test("Refresh asks for a sync with the refresh trigger", async () => {
  givenData({ lastSyncAt: "2026-12-04T10:00:00Z" });
  const { onSync } = renderPage();

  await userEvent.click(await screen.findByRole("button", { name: "Refresh" }));

  expect(onSync).toHaveBeenCalledExactlyOnceWith("refresh");
});

test("Refresh is disabled while its request is pending", async () => {
  givenData();
  const pending = Promise.withResolvers<void>();
  const { onSync } = renderPage(
    vi.fn(),
    vi.fn().mockReturnValue(pending.promise),
  );

  await userEvent.click(await screen.findByRole("button", { name: "Refresh" }));
  expect(onSync).toHaveBeenCalledOnce();
  expect(screen.getByRole("button", { name: "Refresh" })).toBeDisabled();

  pending.resolve();
  await vi.waitFor(() =>
    expect(screen.getByRole("button", { name: "Refresh" })).toBeEnabled(),
  );
});

test("a failed Refresh shows an alert", async () => {
  givenData();
  renderPage(vi.fn(), vi.fn().mockRejectedValue(new Error("boom")));

  await userEvent.click(await screen.findByRole("button", { name: "Refresh" }));

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Couldn't start the refresh",
  );
});

function PageWithSyncTimer() {
  return <DataPage onBack={vi.fn()} onSync={useSyncTimer()} />;
}

test("a Refresh that answers 401 reports it once", async () => {
  givenData();
  vi.mocked(sync).mockRejectedValue(new UnauthorizedError("/api/data/sync"));
  const onUnauthorized = vi.fn();
  render(
    <QueryClientProvider client={createQueryClient(onUnauthorized)}>
      <PageWithSyncTimer />
    </QueryClientProvider>,
  );

  await userEvent.click(await screen.findByRole("button", { name: "Refresh" }));

  await vi.waitFor(() => expect(onUnauthorized).toHaveBeenCalled());
  await act(() => new Promise((resolve) => setTimeout(resolve, 20)));
  expect(onUnauthorized).toHaveBeenCalledOnce();
});

test.each(["syncing", "throttled"] as const)(
  "Refresh is disabled while %s",
  async (state) => {
    givenData({ state });
    renderPage();

    await screen.findByRole("status");
    expect(screen.getByRole("button", { name: "Refresh" })).toBeDisabled();
  },
);

test("Refresh is enabled when up to date", async () => {
  givenData({ state: "up_to_date", lastSyncAt: "2026-12-04T10:00:00Z" });
  renderPage();

  expect(await screen.findByRole("button", { name: "Refresh" })).toBeEnabled();
});

test("no fetch another year button", async () => {
  givenData({ state: "up_to_date", lastSyncAt: "2026-12-04T10:00:00Z" });
  renderPage();

  await screen.findByRole("button", { name: "Refresh" });
  expect(
    screen.queryByRole("button", { name: "Fetch another year" }),
  ).not.toBeInTheDocument();
});

test("Back tells the app", async () => {
  givenData();
  const { onBack } = renderPage();

  await userEvent.click(await screen.findByRole("button", { name: "Back" }));

  expect(onBack).toHaveBeenCalledOnce();
});

async function flush() {
  await act(() => vi.advanceTimersByTimeAsync(100));
}

test("polls every 2 seconds while syncing, then every 5 seconds", async () => {
  vi.useFakeTimers();
  vi.mocked(getStatus)
    .mockResolvedValueOnce(makeStatus({ state: "syncing" }))
    .mockResolvedValue(makeStatus({ state: "up_to_date" }));
  vi.mocked(getActivities).mockResolvedValue([]);
  renderPage();
  await flush();
  expect(screen.getByRole("status")).toHaveTextContent("Syncing…");

  await act(() => vi.advanceTimersByTimeAsync(pollSyncingMs));

  expect(screen.getByRole("status")).toHaveTextContent("Up to date");
  expect(getStatus).toHaveBeenCalledTimes(2);

  await act(() => vi.advanceTimersByTimeAsync(pollIdleMs - 1000));
  expect(getStatus).toHaveBeenCalledTimes(2);
  await act(() => vi.advanceTimersByTimeAsync(1000));
  expect(getStatus).toHaveBeenCalledTimes(3);
});

test("reloads the activities when the last sync time changes", async () => {
  vi.useFakeTimers();
  vi.mocked(getStatus)
    .mockResolvedValueOnce(makeStatus({ lastSyncAt: "2026-12-04T10:00:00Z" }))
    .mockResolvedValue(makeStatus({ lastSyncAt: "2026-12-04T10:05:00Z" }));
  vi.mocked(getActivities).mockResolvedValueOnce([]).mockResolvedValue([run]);
  renderPage();
  await flush();
  expect(screen.getByText("No activities yet")).toBeVisible();

  await act(() => vi.advanceTimersByTimeAsync(pollIdleMs));

  expect(getActivities).toHaveBeenCalledTimes(2);
  expect(screen.getByRole("button", { name: /Morning run/ })).toBeVisible();
});

test("doesn't reload the activities when the last sync time is the same", async () => {
  vi.useFakeTimers();
  givenData({ lastSyncAt: "2026-12-04T10:00:00Z" });
  renderPage();
  await flush();

  await act(() => vi.advanceTimersByTimeAsync(pollIdleMs * 2));

  expect(getStatus).toHaveBeenCalledTimes(3);
  expect(getActivities).toHaveBeenCalledOnce();
});

test("stops polling when the page is closed", async () => {
  vi.useFakeTimers();
  givenData();
  const { unmount } = renderPage();
  await flush();
  expect(getStatus).toHaveBeenCalledOnce();

  unmount();
  await act(() => vi.advanceTimersByTimeAsync(pollIdleMs * 3));

  expect(getStatus).toHaveBeenCalledOnce();
});

test("reloads the activities when the stored count grows during the first backfill", async () => {
  vi.useFakeTimers();
  vi.mocked(getStatus)
    .mockResolvedValueOnce(makeStatus({ state: "syncing", counts: {} }))
    .mockResolvedValue(
      makeStatus({ state: "syncing", counts: { running: 1, cycling: 2 } }),
    );
  vi.mocked(getActivities).mockResolvedValueOnce([]).mockResolvedValue([run]);
  renderPage();
  await flush();
  expect(screen.getByText("No activities yet")).toBeVisible();

  await act(() => vi.advanceTimersByTimeAsync(pollSyncingMs));

  expect(getActivities).toHaveBeenCalledTimes(2);
  expect(screen.getByRole("button", { name: /Morning run/ })).toBeVisible();
});

test("reloads an open run's splits when more splits are computed", async () => {
  vi.useFakeTimers();
  vi.mocked(getStatus)
    .mockResolvedValueOnce(makeStatus({ state: "syncing" }))
    .mockResolvedValueOnce(
      makeStatus({ state: "syncing", splits: { done: 1, total: 3 } }),
    )
    .mockResolvedValue(
      makeStatus({ state: "syncing", splits: { done: 1, total: 3 } }),
    );
  vi.mocked(getActivities).mockResolvedValue([run]);
  vi.mocked(getSplits)
    .mockResolvedValueOnce([])
    .mockResolvedValue([
      { index: 1, distanceM: 1000, durationS: 300, avgHR: 150, partial: false },
    ]);
  renderPage();
  await flush();
  fireEvent.click(screen.getByRole("button", { name: /Morning run/ }));
  await flush();
  expect(screen.getByText("No splits yet")).toBeVisible();

  await act(() => vi.advanceTimersByTimeAsync(pollSyncingMs));

  expect(getSplits).toHaveBeenCalledTimes(2);
  expect(screen.getByRole("table", { name: "Computed splits" })).toBeVisible();

  await act(() => vi.advanceTimersByTimeAsync(pollSyncingMs * 2));
  expect(getSplits).toHaveBeenCalledTimes(2);
});
