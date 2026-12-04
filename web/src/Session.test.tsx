import { act, render, screen } from "@testing-library/react";
import { Suspense } from "react";
import { afterEach, expect, test, vi } from "vitest";
import { Session } from "./Session";

vi.mock("./api/client");

afterEach(() => {
  vi.resetAllMocks();
});

// Session suspends on the session check, which React only resolves inside an
// awaited act(). Returning a promise selects act's async form.
async function renderSession(startedLoggedIn: boolean) {
  const check = Promise.resolve(startedLoggedIn);
  const element = () => (
    <Suspense fallback={<p>Loading…</p>}>
      <Session startedLoggedIn={check} />
    </Suspense>
  );
  let result!: ReturnType<typeof render>;
  await act(() => {
    result = render(element());
    return Promise.resolve();
  });
  return { rerender: () => result.rerender(element()) };
}

test("a re-render keeps showing the login form", async () => {
  const { rerender } = await renderSession(false);
  expect(await screen.findByLabelText("Password")).toBeInTheDocument();

  rerender();

  expect(screen.getByLabelText("Password")).toBeInTheDocument();
  expect(screen.queryByText("You're logged in")).not.toBeInTheDocument();
});

test("a re-render keeps showing the home screen", async () => {
  const { rerender } = await renderSession(true);
  expect(await screen.findByText("You're logged in")).toBeInTheDocument();

  rerender();

  expect(screen.getByText("You're logged in")).toBeInTheDocument();
  expect(screen.queryByLabelText("Password")).not.toBeInTheDocument();
});
