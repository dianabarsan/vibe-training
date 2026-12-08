import { MutationCache, QueryCache, QueryClient } from "@tanstack/react-query";
import { UnauthorizedError } from "./api/errors";

const defaultRetries = 3;

/**
 * A client that doesn't retry a 401 and reports it once, so the app can send
 * the user back to the login screen. It also empties its cache then.
 */
export function createQueryClient(onUnauthorized: () => void): QueryClient {
  // One failed request can fail several mutations (a mutation that wraps
  // another rethrows its error), so each error is reported once.
  const reported = new WeakSet<Error>();
  const onError = (error: Error) => {
    if (!(error instanceof UnauthorizedError) || reported.has(error)) return;
    reported.add(error);
    // Drop cached data so the next login doesn't show the old session's.
    client.clear();
    onUnauthorized();
  };
  const client = new QueryClient({
    queryCache: new QueryCache({ onError }),
    mutationCache: new MutationCache({ onError }),
    defaultOptions: {
      queries: {
        retry: (failureCount, error) =>
          !(error instanceof UnauthorizedError) &&
          failureCount < defaultRetries,
      },
    },
  });
  return client;
}
