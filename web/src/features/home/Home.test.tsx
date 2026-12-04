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
  render(<Home onLoggedOut={onLoggedOut} onOpenData={vi.fn()} />);

  await userEvent.click(screen.getByRole("button", { name: "Log out" }));

  expect(onLoggedOut).toHaveBeenCalledOnce();
});

test("opens the Data page", async () => {
  const onOpenData = vi.fn();
  render(<Home onLoggedOut={vi.fn()} onOpenData={onOpenData} />);

  await userEvent.click(screen.getByRole("button", { name: "Data" }));

  expect(onOpenData).toHaveBeenCalledOnce();
});
