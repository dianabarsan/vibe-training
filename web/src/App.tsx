import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { Suspense, useState } from "react";
import { me } from "./api/client";
import { ErrorBoundary } from "./ErrorBoundary";
import { Session } from "./Session";

/** The whole app: checks the session once at startup, then shows a screen. */
export function App() {
  // Kept in state so the check runs once: Session suspends on it, and a
  // promise created during its render would be new on every retry.
  const [startedLoggedIn] = useState(me);

  const [queryClient] = useState(() => new QueryClient());

  return (
    <ErrorBoundary>
      <QueryClientProvider client={queryClient}>
        <Suspense fallback={<p>Loading…</p>}>
          <Session startedLoggedIn={startedLoggedIn} />
        </Suspense>
      </QueryClientProvider>
    </ErrorBoundary>
  );
}
