import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import { RefusedError } from "../../api/chats";
import { MessageBox } from "./MessageBox";

function renderBox({
  onSend = vi.fn().mockResolvedValue(undefined),
  isDisabled = false,
  canSend = true,
} = {}) {
  render(
    <MessageBox onSend={onSend} isDisabled={isDisabled} canSend={canSend} />,
  );
  return { onSend };
}

function box() {
  return screen.getByRole("textbox", { name: "Message" });
}

function sendButton() {
  return screen.getByRole("button", { name: "Send" });
}

test("sends the typed text and empties the box", async () => {
  const { onSend } = renderBox();

  await userEvent.type(box(), "How did I sleep?");
  await userEvent.click(sendButton());

  expect(onSend).toHaveBeenCalledWith("How did I sleep?");
  expect(box()).toHaveValue("");
});

test("a refused message shows the server's reason and keeps the text", async () => {
  renderBox({
    onSend: vi
      .fn()
      .mockRejectedValue(new RefusedError("/api/chats", "text is too long")),
  });

  await userEvent.type(box(), "Hi");
  await userEvent.click(sendButton());

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "text is too long",
  );
  expect(box()).toHaveValue("Hi");
});

test("a failed send says so and keeps the text", async () => {
  renderBox({ onSend: vi.fn().mockRejectedValue(new TypeError("offline")) });

  await userEvent.type(box(), "Hi");
  await userEvent.click(sendButton());

  expect(await screen.findByRole("alert")).toHaveTextContent("Couldn't send");
  expect(box()).toHaveValue("Hi");
});

test("Send stays disabled while sending", async () => {
  let finish = () => {};
  const onSend = vi.fn(
    () =>
      new Promise<void>((resolve) => {
        finish = resolve;
      }),
  );
  renderBox({ onSend });

  await userEvent.type(box(), "Hi");
  await userEvent.click(sendButton());

  expect(screen.getByRole("button", { name: "Sending…" })).toBeDisabled();
  finish();
  expect(await screen.findByRole("button", { name: "Send" })).toBeEnabled();
});

test("text typed while the send runs is kept", async () => {
  let finish = () => {};
  const onSend = vi.fn(
    () =>
      new Promise<void>((resolve) => {
        finish = resolve;
      }),
  );
  renderBox({ onSend });
  await userEvent.type(box(), "Hi");
  await userEvent.click(sendButton());

  await userEvent.type(box(), " there");
  finish();

  expect(await screen.findByRole("button", { name: "Send" })).toBeEnabled();
  expect(box()).toHaveValue("Hi there");
});

test("a disabled box can't be typed in or sent", () => {
  renderBox({ isDisabled: true });

  expect(box()).toBeDisabled();
  expect(sendButton()).toBeDisabled();
});

test("when it can't send, Send is disabled but typing still works", async () => {
  renderBox({ canSend: false });

  await userEvent.type(box(), "Hi");

  expect(box()).toHaveValue("Hi");
  expect(sendButton()).toBeDisabled();
});

test("whitespace-only text is not sent", async () => {
  const { onSend } = renderBox();

  await userEvent.type(box(), "   ");
  await userEvent.click(sendButton());

  expect(onSend).not.toHaveBeenCalled();
});
