import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { logout } from "../../api/client";
import { Home } from "./Home";

vi.mock("../../api/client");

afterEach(() => {
  vi.resetAllMocks();
});

test("tells the app when logging out worked", async () => {
  vi.mocked(logout).mockResolvedValue();
  const onLoggedOut = vi.fn();
  render(
    <Home
      onLoggedOut={onLoggedOut}
      onOpenData={vi.fn()}
      onOpenChat={vi.fn()}
      onOpenMemory={vi.fn()}
    />,
  );

  await userEvent.click(screen.getByRole("button", { name: "Log out" }));

  expect(onLoggedOut).toHaveBeenCalledOnce();
});

test("opens the Data page", async () => {
  const onOpenData = vi.fn();
  render(
    <Home
      onLoggedOut={vi.fn()}
      onOpenData={onOpenData}
      onOpenChat={vi.fn()}
      onOpenMemory={vi.fn()}
    />,
  );

  await userEvent.click(screen.getByRole("button", { name: "Data" }));

  expect(onOpenData).toHaveBeenCalledOnce();
});

test("opens the Chat page", async () => {
  const onOpenChat = vi.fn();
  render(
    <Home
      onLoggedOut={vi.fn()}
      onOpenData={vi.fn()}
      onOpenChat={onOpenChat}
      onOpenMemory={vi.fn()}
    />,
  );

  await userEvent.click(screen.getByRole("button", { name: "Chat" }));

  expect(onOpenChat).toHaveBeenCalledOnce();
});

test("opens the Memory page", async () => {
  const onOpenMemory = vi.fn();
  render(
    <Home
      onLoggedOut={vi.fn()}
      onOpenData={vi.fn()}
      onOpenChat={vi.fn()}
      onOpenMemory={onOpenMemory}
    />,
  );

  await userEvent.click(screen.getByRole("button", { name: "Memory" }));

  expect(onOpenMemory).toHaveBeenCalledOnce();
});
