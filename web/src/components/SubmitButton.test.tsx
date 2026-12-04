import { render, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import { SubmitButton } from "./SubmitButton";

function inForm(label: string) {
  return (
    <form action={() => {}}>
      <SubmitButton label={label} busyLabel="Working…" />
    </form>
  );
}

test("shows its label and is enabled while no action runs", () => {
  render(inForm("Save"));

  expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();
});

test("follows a changed label on re-render", () => {
  const { rerender } = render(inForm("Save"));

  rerender(inForm("Send"));

  expect(screen.getByRole("button", { name: "Send" })).toBeEnabled();
  expect(
    screen.queryByRole("button", { name: "Save" }),
  ).not.toBeInTheDocument();
});

test("keeps its label when re-rendered with the same props", () => {
  const { rerender } = render(inForm("Save"));

  rerender(inForm("Save"));

  expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();
});
