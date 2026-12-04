import { expect, test, vi } from "vitest";
import { UnauthorizedError } from "./api/errors";
import { createQueryClient } from "./queryClient";

test("a rejected query reports UnauthorizedError once, without retrying", async () => {
  const onUnauthorized = vi.fn();
  const client = createQueryClient(onUnauthorized);
  const queryFn = vi.fn(() => Promise.reject(new UnauthorizedError("/x")));

  await expect(
    client.fetchQuery({ queryKey: ["a"], queryFn, retryDelay: 0 }),
  ).rejects.toBeInstanceOf(UnauthorizedError);

  expect(queryFn).toHaveBeenCalledOnce();
  expect(onUnauthorized).toHaveBeenCalledOnce();
});

test("other errors retry 3 times and aren't reported", async () => {
  const onUnauthorized = vi.fn();
  const client = createQueryClient(onUnauthorized);
  const queryFn = vi.fn(() => Promise.reject(new Error("boom")));

  await expect(
    client.fetchQuery({ queryKey: ["a"], queryFn, retryDelay: 0 }),
  ).rejects.toThrow("boom");

  expect(queryFn).toHaveBeenCalledTimes(4);
  expect(onUnauthorized).not.toHaveBeenCalled();
});

test("a rejected mutation reports UnauthorizedError", async () => {
  const onUnauthorized = vi.fn();
  const client = createQueryClient(onUnauthorized);

  await client
    .getMutationCache()
    .build(client, {
      mutationFn: () => Promise.reject(new UnauthorizedError("/x")),
    })
    .execute(undefined)
    .catch(() => undefined);

  expect(onUnauthorized).toHaveBeenCalledOnce();
});
