import { QueryClientProvider } from "@tanstack/react-query";
import { use, useEffect, useEffectEvent, useState } from "react";
import { DataPage } from "./features/data/DataPage";
import { Home } from "./features/home/Home";
import { LoginForm } from "./features/login/LoginForm";
import { useSyncTimer } from "./features/sync/useSyncTimer";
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

  if (session === "loggedOut") {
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
  return (
    <QueryClientProvider client={queryClient}>
      <LoggedIn
        isDataOpen={session === "data"}
        onLoggedOut={() => setSession("loggedOut")}
        onOpenData={() => setSession("data")}
        onBack={() => setSession("home")}
      />
    </QueryClientProvider>
  );
}

type LoggedInProps = {
  isDataOpen: boolean;
  onLoggedOut: () => void;
  onOpenData: () => void;
  onBack: () => void;
};

/** Home or the Data page. Mounted only while logged in, so it owns the sync timer. */
function LoggedIn({
  isDataOpen,
  onLoggedOut,
  onOpenData,
  onBack,
}: LoggedInProps) {
  const startSync = useSyncTimer();
  const syncOnOpen = useEffectEvent(() => {
    // Silent on failure: no new UI for it yet. A 401 still ends the session.
    startSync("app_open").catch(() => {});
  });
  // In development StrictMode runs this effect twice, so a second app_open is
  // sent; the server skips it (extra syncs are ignored on purpose).
  useEffect(() => syncOnOpen(), []);

  if (isDataOpen) return <DataPage onBack={onBack} onSync={startSync} />;
  return <Home onLoggedOut={onLoggedOut} onOpenData={onOpenData} />;
}
