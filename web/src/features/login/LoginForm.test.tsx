import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { login } from "../../api/client";
import { LoginForm } from "./LoginForm";

vi.mock("../../api/client");

afterEach(() => {
  vi.resetAllMocks();
});

async function submitPassword(password: string) {
  const user = userEvent.setup();
  await user.type(screen.getByLabelText("Password"), password);
  await user.click(screen.getByRole("button", { name: "Log in" }));
}

test("the password field suits a password manager and a phone", () => {
  render(<LoginForm onLoggedIn={vi.fn()} />);

  const field = screen.getByLabelText("Password");
  expect(field).toHaveAttribute("type", "password");
  expect(field).toHaveAttribute("autocomplete", "current-password");
  expect(field).toBeRequired();
});

test("tells the app when the password is right", async () => {
  vi.mocked(login).mockResolvedValue("ok");
  const onLoggedIn = vi.fn();
  render(<LoginForm onLoggedIn={onLoggedIn} />);

  await submitPassword("pw");

  expect(login).toHaveBeenCalledWith("pw");
  expect(onLoggedIn).toHaveBeenCalledOnce();
});

test("the Enter key submits the form", async () => {
  vi.mocked(login).mockResolvedValue("ok");
  render(<LoginForm onLoggedIn={vi.fn()} />);

  await userEvent.type(screen.getByLabelText("Password"), "pw{Enter}");

  expect(login).toHaveBeenCalledWith("pw");
});

test("shows an error on wrong password", async () => {
  vi.mocked(login).mockResolvedValue("wrong");
  const onLoggedIn = vi.fn();
  render(<LoginForm onLoggedIn={onLoggedIn} />);

  await submitPassword("pw");

  expect(await screen.findByRole("alert")).toHaveTextContent("Wrong password");
  expect(onLoggedIn).not.toHaveBeenCalled();
});

test("shows a wait message when limited", async () => {
  vi.mocked(login).mockResolvedValue("limited");
  render(<LoginForm onLoggedIn={vi.fn()} />);

  await submitPassword("pw");

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Too many attempts",
  );
});

test("shows a connection error when the server can't be reached", async () => {
  vi.mocked(login).mockRejectedValue(new TypeError("Failed to fetch"));
  render(<LoginForm onLoggedIn={vi.fn()} />);

  await submitPassword("pw");

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Couldn't reach the server",
  );
});

test("shows a general error when the server answers unexpectedly", async () => {
  vi.mocked(login).mockResolvedValue("unexpected");
  const onLoggedIn = vi.fn();
  render(<LoginForm onLoggedIn={onLoggedIn} />);

  await submitPassword("pw");

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Something went wrong. Try again.",
  );
  expect(onLoggedIn).not.toHaveBeenCalled();
});

test("the button shows it's busy while logging in", async () => {
  const { promise, resolve } = Promise.withResolvers<"ok">();
  vi.mocked(login).mockReturnValue(promise);
  render(<LoginForm onLoggedIn={vi.fn()} />);

  await submitPassword("pw");

  expect(
    await screen.findByRole("button", { name: "Logging in…" }),
  ).toBeDisabled();
  resolve("ok");
  expect(await screen.findByRole("button", { name: "Log in" })).toBeEnabled();
});

test("a repeated wrong password is announced again", async () => {
  const first = Promise.withResolvers<"wrong">();
  const second = Promise.withResolvers<"wrong">();
  vi.mocked(login)
    .mockReturnValueOnce(first.promise)
    .mockReturnValueOnce(second.promise);
  render(<LoginForm onLoggedIn={vi.fn()} />);
  const user = userEvent.setup();

  await user.type(screen.getByLabelText("Password"), "pw");
  await user.click(screen.getByRole("button", { name: "Log in" }));
  first.resolve("wrong");
  expect(await screen.findByRole("alert")).toHaveTextContent("Wrong password");

  // React clears the form after each attempt, so the password is typed again.
  await user.type(screen.getByLabelText("Password"), "pw");
  await user.click(screen.getByRole("button", { name: "Log in" }));
  // The old alert goes away while the new attempt runs, so the next one is a
  // fresh announcement rather than unchanged text.
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  second.resolve("wrong");
  expect(await screen.findByRole("alert")).toHaveTextContent("Wrong password");
});

test("a re-render keeps the error and the enabled button", async () => {
  vi.mocked(login).mockResolvedValue("wrong");
  const { rerender } = render(<LoginForm onLoggedIn={vi.fn()} />);
  await submitPassword("pw");
  expect(await screen.findByRole("alert")).toHaveTextContent("Wrong password");

  rerender(<LoginForm onLoggedIn={vi.fn()} />);

  expect(screen.getByRole("alert")).toHaveTextContent("Wrong password");
  expect(screen.getByRole("button", { name: "Log in" })).toBeEnabled();
});
