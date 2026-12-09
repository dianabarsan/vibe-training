import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { getChat, getChats, isLlmConnected } from "../../api/chats";
import { getStatus } from "../../api/data";
import { ChatPage } from "./ChatPage";
import { FakeEventSource } from "./fakeEventSource";
import { testRow } from "./testRows";

vi.mock("../../api/data");
vi.mock("../../api/chats", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/chats")>()),
  getChat: vi.fn(),
  getChats: vi.fn(),
  isLlmConnected: vi.fn(),
}));

beforeEach(() => {
  vi.stubGlobal("EventSource", FakeEventSource);
  vi.mocked(isLlmConnected).mockResolvedValue(true);
  vi.mocked(getStatus).mockReturnValue(new Promise(() => {}));
  vi.mocked(getChats).mockResolvedValue([
    {
      id: 7,
      title: "Tempo run plan",
      startedAt: "2026-12-08T09:00:00Z",
      lastMessageAt: "2026-12-08T09:00:00Z",
    },
  ]);
  vi.mocked(getChat).mockResolvedValue({
    id: 7,
    title: "Tempo run plan",
    startedAt: "2026-12-08T09:00:00Z",
    lastMessageAt: "2026-12-08T09:00:00Z",
    rows: [testRow({ content: "Plan a tempo run" })],
    turnRunning: false,
  });
});

afterEach(() => {
  vi.resetAllMocks();
  vi.unstubAllGlobals();
});

function renderPage() {
  const onBack = vi.fn();
  const onSync = vi.fn().mockResolvedValue(undefined);
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      <ChatPage onBack={onBack} onSync={onSync} />
    </QueryClientProvider>,
  );
  return { onBack, onSync };
}

function back() {
  return userEvent.click(screen.getByRole("button", { name: "Back" }));
}

test("opens on the chat list; Back goes home", async () => {
  const { onBack } = renderPage();
  expect(
    await screen.findByRole("button", { name: "Tempo run plan" }),
  ).toBeVisible();

  await back();

  expect(onBack).toHaveBeenCalledOnce();
});

test("a picked chat opens; Back returns to the list", async () => {
  const { onBack } = renderPage();
  await userEvent.click(
    await screen.findByRole("button", { name: "Tempo run plan" }),
  );
  expect(await screen.findByText("Plan a tempo run")).toBeVisible();

  await back();

  expect(
    await screen.findByRole("button", { name: "Tempo run plan" }),
  ).toBeVisible();
  expect(onBack).not.toHaveBeenCalled();
});

test("New chat opens a blank chat", async () => {
  const { onSync } = renderPage();

  await userEvent.click(screen.getByRole("button", { name: "New chat" }));

  expect(onSync).toHaveBeenCalledWith("new_chat");
  expect(screen.getByRole("textbox", { name: "Message" })).toHaveValue("");
  expect(
    screen.queryByRole("button", { name: "Tempo run plan" }),
  ).not.toBeInTheDocument();
});
