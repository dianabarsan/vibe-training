import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { getChats } from "../../api/chats";
import { ChatList } from "./ChatList";

vi.mock("../../api/chats");

afterEach(() => {
  vi.resetAllMocks();
});

function renderList(onSync = vi.fn().mockResolvedValue(undefined)) {
  const onOpen = vi.fn();
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      <ChatList onOpen={onOpen} onSync={onSync} />
    </QueryClientProvider>,
  );
  return { onOpen, onSync };
}

function chat(id: number, title: string, lastMessageAt: string) {
  return {
    id,
    title,
    startedAt: lastMessageAt,
    lastMessageAt,
  };
}

test("lists the chats newest first, as the server sends them", async () => {
  vi.mocked(getChats).mockResolvedValue([
    chat(2, "Tempo run plan", "2026-12-08T09:00:00Z"),
    chat(1, "Sleep last week", "2026-12-01T09:00:00Z"),
  ]);
  renderList();

  const list = await screen.findByRole("list", { name: "Chats" });
  const titles = within(list)
    .getAllByRole("button")
    .map((button) => button.textContent);
  expect(titles).toEqual(["Tempo run plan", "Sleep last week"]);
});

test("picking a chat opens it", async () => {
  vi.mocked(getChats).mockResolvedValue([
    chat(2, "Tempo run plan", "2026-12-08T09:00:00Z"),
  ]);
  const { onOpen } = renderList();

  await userEvent.click(
    await screen.findByRole("button", { name: "Tempo run plan" }),
  );

  expect(onOpen).toHaveBeenCalledWith(2);
});

test("New chat starts a sync and opens a blank chat", async () => {
  vi.mocked(getChats).mockResolvedValue([]);
  const { onOpen, onSync } = renderList();

  await userEvent.click(screen.getByRole("button", { name: "New chat" }));

  expect(onSync).toHaveBeenCalledWith("new_chat");
  expect(onOpen).toHaveBeenCalledWith(null);
});

test("New chat still opens when the sync can't start", async () => {
  vi.mocked(getChats).mockResolvedValue([]);
  const { onOpen } = renderList(vi.fn().mockRejectedValue(new Error("500")));

  await userEvent.click(screen.getByRole("button", { name: "New chat" }));

  expect(onOpen).toHaveBeenCalledWith(null);
});

test("says when there are no chats", async () => {
  vi.mocked(getChats).mockResolvedValue([]);
  renderList();

  expect(await screen.findByText("No chats yet.")).toBeVisible();
});

test("shows loading until the chats arrive", () => {
  vi.mocked(getChats).mockReturnValue(new Promise(() => {}));
  renderList();

  expect(screen.getByText("Loading…")).toBeVisible();
});

test("says when the chats can't be loaded", async () => {
  vi.mocked(getChats).mockRejectedValue(new Error("500"));
  renderList();

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Couldn't load the chats",
  );
});
