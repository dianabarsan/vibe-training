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
  render(<Home onLoggedOut={onLoggedOut} />);

  await userEvent.click(screen.getByRole("button", { name: "Log out" }));

  expect(onLoggedOut).toHaveBeenCalledOnce();
});

test("a re-render keeps the logout error and the enabled button", async () => {
  vi.mocked(logout).mockRejectedValue(new TypeError("Failed to fetch"));
  const { rerender } = render(<Home onLoggedOut={vi.fn()} />);
  await userEvent.click(screen.getByRole("button", { name: "Log out" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Couldn't log out",
  );

  rerender(<Home onLoggedOut={vi.fn()} />);

  expect(screen.getByRole("alert")).toHaveTextContent("Couldn't log out");
  expect(screen.getByRole("button", { name: "Log out" })).toBeEnabled();
});
