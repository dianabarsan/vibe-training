import { QueryClientProvider } from "@tanstack/react-query";
import { use, useState } from "react";
import { DataPage } from "./features/data/DataPage";
import { Home } from "./features/home/Home";
import { LoginForm } from "./features/login/LoginForm";
import { createQueryClient } from "./queryClient";

type SessionProps = {
  startedLoggedIn: Promise<boolean>;
};

type SessionState = "home" | "data" | "loggedOut";

/** Shows the login form, home or the Data page, starting from the session check. */
export function Session({ startedLoggedIn }: SessionProps) {
  const [session, setSession] = useState<SessionState>(
    use(startedLoggedIn) ? "home" : "loggedOut",
  );
  const [hasExpired, setHasExpired] = useState(false);
  // Owned here so a 401 from any query can end the session.
  const [queryClient] = useState(() =>
    createQueryClient(() => {
      setHasExpired(true);
      setSession("loggedOut");
    }),
  );

  if (session === "data") {
    return (
      <QueryClientProvider client={queryClient}>
        <DataPage onBack={() => setSession("home")} />
      </QueryClientProvider>
    );
  }
  if (session === "home") {
    return (
      <Home
        onLoggedOut={() => setSession("loggedOut")}
        onOpenData={() => setSession("data")}
      />
    );
  }
  return (
    <LoginForm
      notice={hasExpired ? "Your session ended. Log in again." : undefined}
      onLoggedIn={() => {
        setHasExpired(false);
        setSession("home");
      }}
    />
  );
}
