import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { UnauthorizedError } from "../../api/errors";
import { createQueryClient } from "../../queryClient";
import { useSyncTimer } from "../sync/useSyncTimer";
import {
  FetchHistoryError,
  fetchHistory,
  getActivities,
  sync,
  getSplits,
  getStatus,
  refreshActivity,
  type Activity,
  type Split,
  type Status,
} from "../../api/data";
import { DataPage } from "./DataPage";

// Automocked, but the error class stays real: the page tells it apart.
vi.mock("../../api/data", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/data")>()),
  getStatus: vi.fn(),
  getActivities: vi.fn(),
  getSplits: vi.fn(),
  sync: vi.fn(),
  stopSync: vi.fn(),
  fetchHistory: vi.fn(),
  refreshActivity: vi.fn(),
}));

afterEach(() => {
  vi.resetAllMocks();
  vi.useRealTimers();
});

const pollSyncingMs = 2000;
const pollIdleMs = 5000;

function makeStatus(overrides: Partial<Status> = {}): Status {
  return {
    state: "idle",
    retryAt: null,
    lastSyncAt: null,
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

test("only a run row has its own refresh button", async () => {
  givenData({}, [run, strength]);
  renderPage();

  const runRow = (await screen.findByText(/Morning run/)).closest("li")!;
  const strengthRow = screen.getByText(/Leg day/).closest("li")!;

  expect(
    within(runRow).getByRole("button", {
      name: "Refresh the run of 2026-12-03",
    }),
  ).toHaveTextContent("Refresh");
  expect(within(strengthRow).queryByRole("button")).not.toBeInTheDocument();
});

test("a run's refresh button asks to refresh that run", async () => {
  givenData({}, [run]);
  vi.mocked(refreshActivity).mockResolvedValue();
  renderPage();

  await userEvent.click(
    await screen.findByRole("button", {
      name: "Refresh the run of 2026-12-03",
    }),
  );

  expect(refreshActivity).toHaveBeenCalledExactlyOnceWith(7);
  await vi.waitFor(() => expect(getStatus).toHaveBeenCalledTimes(2));
});

test("a failed run refresh is logged and shows nothing", async () => {
  givenData({}, [run]);
  const failure = new Error("throttled");
  vi.mocked(refreshActivity).mockRejectedValue(failure);
  const logError = vi.spyOn(console, "error").mockImplementation(() => {});
  renderPage();

  await userEvent.click(
    await screen.findByRole("button", {
      name: "Refresh the run of 2026-12-03",
    }),
  );

  await vi.waitFor(() => expect(logError).toHaveBeenCalledWith(failure));
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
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

    expect(
      await screen.findByRole("button", { name: "Refresh" }),
    ).toBeDisabled();
  },
);

test("Refresh is enabled when idle", async () => {
  givenData({ state: "idle", lastSyncAt: "2026-12-04T10:00:00Z" });
  renderPage();

  expect(await screen.findByRole("button", { name: "Refresh" })).toBeEnabled();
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
    .mockResolvedValue(makeStatus({ state: "idle" }));
  vi.mocked(getActivities).mockResolvedValue([]);
  renderPage();
  await flush();
  expect(getStatus).toHaveBeenCalledOnce();

  await act(() => vi.advanceTimersByTimeAsync(pollSyncingMs));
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

test("shows no status panel", async () => {
  givenData({ lastSyncAt: new Date(Date.now() - 7 * 60_000).toISOString() });
  renderPage();

  await screen.findByRole("button", { name: "Refresh" });
  expect(screen.queryByText(/Last sync/)).not.toBeInTheDocument();
  expect(screen.queryByRole("status")).not.toBeInTheDocument();
  expect(
    screen.queryByText(/Not available from Garmin/),
  ).not.toBeInTheDocument();
});

test("Fetch history posts the chosen date", async () => {
  givenData();
  vi.mocked(fetchHistory).mockResolvedValue(undefined);
  renderPage();
  const user = userEvent.setup();

  const input = await screen.findByLabelText("Fetch history from");
  const button = screen.getByRole("button", { name: "Fetch history" });
  expect(button).toBeDisabled();
  fireEvent.change(input, { target: { value: "2026-01-01" } });
  await user.click(button);

  expect(fetchHistory).toHaveBeenCalledWith("2026-01-01", false);
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

test("Resume fetch history posts a resume", async () => {
  givenData();
  vi.mocked(fetchHistory).mockResolvedValue(undefined);
  renderPage();

  await userEvent.click(
    await screen.findByRole("button", { name: "Resume fetch history" }),
  );

  expect(fetchHistory).toHaveBeenCalledWith("", true);
});

test("a refused fetch history shows the server's message", async () => {
  givenData();
  vi.mocked(fetchHistory).mockRejectedValue(
    new FetchHistoryError(
      "a fetch history is already running",
      "history_running",
    ),
  );
  renderPage();

  await userEvent.click(
    await screen.findByRole("button", { name: "Resume fetch history" }),
  );

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "a fetch history is already running",
  );
});

test("a failed fetch history request shows a general alert", async () => {
  givenData();
  vi.mocked(fetchHistory).mockRejectedValue(new Error("boom"));
  renderPage();

  await userEvent.click(
    await screen.findByRole("button", { name: "Resume fetch history" }),
  );

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Couldn't start the fetch history. Try again.",
  );
});

test("a started fetch history reloads the status", async () => {
  givenData();
  vi.mocked(fetchHistory).mockResolvedValue(undefined);
  renderPage();
  await screen.findByRole("button", { name: "Refresh" });
  expect(getStatus).toHaveBeenCalledOnce();

  await userEvent.click(
    screen.getByRole("button", { name: "Resume fetch history" }),
  );

  await vi.waitFor(() => expect(getStatus).toHaveBeenCalledTimes(2));
});

test("reloads an open run's splits after a sync", async () => {
  vi.useFakeTimers();
  vi.mocked(getStatus)
    .mockResolvedValueOnce(makeStatus({ lastSyncAt: "2026-12-04T10:00:00Z" }))
    .mockResolvedValue(makeStatus({ lastSyncAt: "2026-12-04T10:05:00Z" }));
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

  await act(() => vi.advanceTimersByTimeAsync(pollIdleMs));

  expect(getSplits).toHaveBeenCalledTimes(2);
  expect(screen.getByRole("table", { name: "Computed splits" })).toBeVisible();

  await act(() => vi.advanceTimersByTimeAsync(pollIdleMs * 2));
  expect(getSplits).toHaveBeenCalledTimes(2);
});

test.each(["key_rejected", "not_connected"] as const)(
  "a fetch history refused with %s doesn't end the session",
  async (code) => {
    givenData();
    vi.mocked(fetchHistory).mockRejectedValue(
      new FetchHistoryError("garmin says no", code),
    );
    const onUnauthorized = vi.fn();
    render(
      <QueryClientProvider client={createQueryClient(onUnauthorized)}>
        <PageWithSyncTimer />
      </QueryClientProvider>,
    );

    await userEvent.click(
      await screen.findByRole("button", { name: "Resume fetch history" }),
    );

    expect(await screen.findByRole("alert")).toHaveTextContent(
      "garmin says no",
    );
    expect(onUnauthorized).not.toHaveBeenCalled();
  },
);

test("while syncing, says so", async () => {
  givenData({ state: "syncing" });
  renderPage();

  expect(await screen.findByRole("status")).toHaveTextContent("Syncing…");
});

test.each(["syncing", "throttled"] as const)(
  "disables the fetch history buttons while %s",
  async (state) => {
    givenData({ state });
    renderPage();

    await screen.findByRole("button", { name: "Refresh" });
    fireEvent.change(screen.getByLabelText("Fetch history from"), {
      target: { value: "2026-01-01" },
    });
    expect(
      screen.getByRole("button", { name: "Fetch history" }),
    ).toBeDisabled();
    expect(
      screen.getByRole("button", { name: "Resume fetch history" }),
    ).toBeDisabled();
  },
);

test("when idle, the fetch history buttons are enabled", async () => {
  givenData({ state: "idle" });
  renderPage();

  expect(
    await screen.findByRole("button", { name: "Resume fetch history" }),
  ).toBeEnabled();
  expect(screen.queryByText("Syncing…")).not.toBeInTheDocument();
});

test("a bad date shows the server's message", async () => {
  givenData();
  vi.mocked(fetchHistory).mockRejectedValue(
    new FetchHistoryError("bad date", "bad_date"),
  );
  renderPage();
  const user = userEvent.setup();

  fireEvent.change(await screen.findByLabelText("Fetch history from"), {
    target: { value: "2099-01-01" },
  });
  await user.click(screen.getByRole("button", { name: "Fetch history" }));

  expect(await screen.findByRole("alert")).toHaveTextContent("bad date");
});
