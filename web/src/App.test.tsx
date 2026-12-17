import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { checkAuth, login, logout } from "./api/client";
import { getActivities, getStatus, sync, type Status } from "./api/data";
import { getChats, isLlmConnected } from "./api/chats";
import { getMemory, getVersions } from "./api/memory";
import { UnauthorizedError } from "./api/errors";
import { App } from "./App";

vi.mock("./api/client");
vi.mock("./api/data");
vi.mock("./api/chats");
vi.mock("./api/memory");

afterEach(() => {
  vi.resetAllMocks();
  vi.restoreAllMocks();
});

// App suspends on the session check, which React only resolves inside an
// awaited act(). Returning a promise selects act's async form.
async function renderApp() {
  let result!: ReturnType<typeof render>;
  await act(() => {
    result = render(<App />);
    return Promise.resolve();
  });
  return result;
}

async function logIn(password: string) {
  const user = userEvent.setup();
  await user.type(await screen.findByLabelText("Password"), password);
  await user.click(screen.getByRole("button", { name: "Log in" }));
}

test("shows loading while checking the session", async () => {
  vi.mocked(checkAuth).mockReturnValue(new Promise(() => {}));
  await renderApp();

  expect(screen.getByText("Loading…")).toBeInTheDocument();
});

test("shows login when logged out, then home after correct password", async () => {
  vi.mocked(checkAuth).mockResolvedValue(false);
  vi.mocked(login).mockResolvedValue("ok");
  await renderApp();

  expect(await screen.findByLabelText("Password")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Log in" })).toBeInTheDocument();

  await logIn("pw");

  expect(login).toHaveBeenCalledWith("pw");
  expect(await screen.findByText("You're logged in")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Log out" })).toBeInTheDocument();
});

test("shows home straight away when already logged in", async () => {
  vi.mocked(checkAuth).mockResolvedValue(true);
  await renderApp();

  expect(await screen.findByText("You're logged in")).toBeInTheDocument();
  expect(screen.queryByLabelText("Password")).not.toBeInTheDocument();
});

test("log out returns to the login form", async () => {
  vi.mocked(checkAuth).mockResolvedValue(true);
  vi.mocked(logout).mockResolvedValue();
  await renderApp();

  await userEvent.click(await screen.findByRole("button", { name: "Log out" }));

  expect(await screen.findByLabelText("Password")).toBeInTheDocument();
  expect(logout).toHaveBeenCalledOnce();
});

test("stays home and says so when logging out fails", async () => {
  vi.mocked(checkAuth).mockResolvedValue(true);
  vi.mocked(logout).mockRejectedValue(new TypeError("Failed to fetch"));
  await renderApp();

  await userEvent.click(await screen.findByRole("button", { name: "Log out" }));

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Couldn't log out",
  );
  expect(screen.getByText("You're logged in")).toBeInTheDocument();
});

test("a repeated logout failure is announced again", async () => {
  vi.mocked(checkAuth).mockResolvedValue(true);
  const first = Promise.withResolvers<void>();
  const second = Promise.withResolvers<void>();
  vi.mocked(logout)
    .mockReturnValueOnce(first.promise)
    .mockReturnValueOnce(second.promise);
  await renderApp();
  const user = userEvent.setup();

  await user.click(await screen.findByRole("button", { name: "Log out" }));
  first.reject(new TypeError("Failed to fetch"));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Couldn't log out",
  );

  await user.click(screen.getByRole("button", { name: "Log out" }));
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  second.reject(new TypeError("Failed to fetch"));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Couldn't log out",
  );
});

test("shows a friendly error when the session check fails", async () => {
  // React logs the caught error; keep the test output clean.
  vi.spyOn(console, "error").mockImplementation(() => {});
  vi.mocked(checkAuth).mockRejectedValue(new TypeError("Failed to fetch"));
  await renderApp();

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Something went wrong",
  );
});

test("a parent re-render keeps the screen and doesn't check the session again", async () => {
  vi.mocked(checkAuth).mockResolvedValue(false);
  const { rerender } = await renderApp();
  expect(await screen.findByLabelText("Password")).toBeInTheDocument();

  rerender(<App />);

  expect(screen.getByLabelText("Password")).toBeInTheDocument();
  expect(checkAuth).toHaveBeenCalledOnce();
});

test("switches between home and the Data page", async () => {
  vi.mocked(checkAuth).mockResolvedValue(true);
  vi.mocked(getStatus).mockResolvedValue({
    state: "up_to_date",
    retryAt: null,
    lastSyncAt: null,
    skippedItems: 0,
    unavailable: [],
    counts: {},
    health: {},
    splits: { done: 0, total: 0 },
    historyFrom: "",
  });
  vi.mocked(getActivities).mockResolvedValue([]);
  await renderApp();
  const user = userEvent.setup();

  await user.click(await screen.findByRole("button", { name: "Data" }));
  expect(await screen.findByText("Up to date")).toBeInTheDocument();
  expect(screen.queryByText("You're logged in")).not.toBeInTheDocument();

  await user.click(screen.getByRole("button", { name: "Back" }));
  expect(screen.getByText("You're logged in")).toBeInTheDocument();
});

test("switches between home and the Chat page", async () => {
  vi.mocked(checkAuth).mockResolvedValue(true);
  vi.mocked(getChats).mockResolvedValue([]);
  vi.mocked(isLlmConnected).mockResolvedValue(true);
  await renderApp();
  const user = userEvent.setup();

  await user.click(await screen.findByRole("button", { name: "Chat" }));
  expect(await screen.findByText("No chats yet.")).toBeInTheDocument();
  expect(screen.queryByText("You're logged in")).not.toBeInTheDocument();

  await user.click(screen.getByRole("button", { name: "Back" }));
  expect(screen.getByText("You're logged in")).toBeInTheDocument();
});

test("switches between home and the Memory page", async () => {
  vi.mocked(checkAuth).mockResolvedValue(true);
  vi.mocked(getMemory).mockResolvedValue({ aboutMe: null, chatEntries: [] });
  vi.mocked(getVersions).mockResolvedValue([]);
  vi.mocked(isLlmConnected).mockResolvedValue(true);
  await renderApp();
  const user = userEvent.setup();

  await user.click(await screen.findByRole("button", { name: "Memory" }));
  expect(await screen.findByText("0 entries")).toBeInTheDocument();
  expect(screen.queryByText("You're logged in")).not.toBeInTheDocument();

  await user.click(screen.getByRole("button", { name: "Back" }));
  expect(screen.getByText("You're logged in")).toBeInTheDocument();
});

test("New chat on the Chat page starts a new_chat sync", async () => {
  vi.mocked(checkAuth).mockResolvedValue(true);
  vi.mocked(sync).mockResolvedValue();
  vi.mocked(getChats).mockResolvedValue([]);
  vi.mocked(isLlmConnected).mockResolvedValue(true);
  vi.mocked(getStatus).mockResolvedValue(loadedStatus);
  await renderApp();

  await userEvent.click(await screen.findByRole("button", { name: "Chat" }));
  await userEvent.click(
    await screen.findByRole("button", { name: "New chat" }),
  );

  expect(sync).toHaveBeenLastCalledWith("new_chat");
});

async function openDataPage() {
  vi.mocked(checkAuth).mockResolvedValue(true);
  await renderApp();
  await userEvent.click(await screen.findByRole("button", { name: "Data" }));
}

const loadedStatus: Status = {
  state: "up_to_date",
  retryAt: null,
  lastSyncAt: "2026-12-04T10:00:00Z",
  skippedItems: 0,
  unavailable: [],
  counts: {},
  health: {},
  splits: { done: 0, total: 0 },
  historyFrom: "",
};

test("a 401 while loading the Data page returns to the login screen", async () => {
  vi.mocked(getStatus).mockRejectedValue(new UnauthorizedError("/s"));
  vi.mocked(getActivities).mockResolvedValue([]);
  await openDataPage();

  expect(await screen.findByLabelText("Password")).toBeInTheDocument();
  expect(screen.getByRole("alert")).toHaveTextContent(
    "Your session ended. Log in again.",
  );
});

test("a 401 from Refresh returns to the login screen", async () => {
  vi.mocked(getStatus).mockResolvedValue(loadedStatus);
  vi.mocked(getActivities).mockResolvedValue([]);
  vi.mocked(sync).mockImplementation((trigger) =>
    trigger === "refresh"
      ? Promise.reject(new UnauthorizedError("/r"))
      : Promise.resolve(),
  );
  await openDataPage();

  await userEvent.click(await screen.findByRole("button", { name: "Refresh" }));

  expect(await screen.findByLabelText("Password")).toBeInTheDocument();
});

test("syncs once when the app opens logged in", async () => {
  vi.mocked(checkAuth).mockResolvedValue(true);
  vi.mocked(sync).mockResolvedValue();
  await renderApp();

  await screen.findByText("You're logged in");

  expect(sync).toHaveBeenCalledExactlyOnceWith("app_open");
});

test("syncs once after logging in", async () => {
  vi.mocked(checkAuth).mockResolvedValue(false);
  vi.mocked(login).mockResolvedValue("ok");
  vi.mocked(sync).mockResolvedValue();
  await renderApp();
  await logIn("pw");

  await screen.findByText("You're logged in");

  expect(sync).toHaveBeenCalledExactlyOnceWith("app_open");
});

test("opening the Data page does not sync again", async () => {
  vi.mocked(checkAuth).mockResolvedValue(true);
  vi.mocked(sync).mockResolvedValue();
  vi.mocked(getStatus).mockResolvedValue(loadedStatus);
  vi.mocked(getActivities).mockResolvedValue([]);
  await renderApp();

  await userEvent.click(await screen.findByRole("button", { name: "Data" }));
  await screen.findByText("Up to date");

  expect(sync).toHaveBeenCalledTimes(1);
});

test("the timer stops on logout", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    vi.mocked(checkAuth).mockResolvedValue(true);
    vi.mocked(logout).mockResolvedValue();
    vi.mocked(sync).mockResolvedValue();
    await renderApp();
    await userEvent.click(
      await screen.findByRole("button", { name: "Log out" }),
    );
    await screen.findByLabelText("Password");

    await act(() => vi.advanceTimersByTimeAsync(30 * 60_000));

    expect(sync).toHaveBeenCalledTimes(1);
  } finally {
    vi.useRealTimers();
  }
});

test("logging in again after the session ended shows home without the notice", async () => {
  vi.mocked(getStatus).mockRejectedValue(new UnauthorizedError("/s"));
  vi.mocked(getActivities).mockResolvedValue([]);
  vi.mocked(login).mockResolvedValue("ok");
  await openDataPage();
  await screen.findByLabelText("Password");

  await logIn("pw");

  expect(await screen.findByText("You're logged in")).toBeInTheDocument();
});
