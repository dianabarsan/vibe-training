import { QueryClientProvider } from "@tanstack/react-query";
import { use, useEffect, useEffectEvent, useState } from "react";
import { ChatPage } from "./features/chat/ChatPage";
import { DataPage } from "./features/data/DataPage";
import { Home } from "./features/home/Home";
import { LoginForm } from "./features/login/LoginForm";
import { MemoryPage } from "./features/memory/MemoryPage";
import { useSyncTimer } from "./features/sync/useSyncTimer";
import { createQueryClient } from "./queryClient";

type SessionProps = {
  startedLoggedIn: Promise<boolean>;
};

/** The page shown while logged in. */
type Page = "home" | "data" | "chat" | "memory";

type SessionState = Page | "loggedOut";

/** Shows the login form, home, or a page, starting from the session check. */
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
        page={session}
        onLoggedOut={() => setSession("loggedOut")}
        onOpen={setSession}
      />
    </QueryClientProvider>
  );
}

type LoggedInProps = {
  page: Page;
  onLoggedOut: () => void;
  onOpen: (page: Page) => void;
};

/** Home or a page. Mounted only while logged in, so it owns the sync timer. */
function LoggedIn({ page, onLoggedOut, onOpen }: LoggedInProps) {
  const startSync = useSyncTimer();
  const syncOnOpen = useEffectEvent(() => {
    // Silent on failure: no new UI for it yet. A 401 still ends the session.
    startSync("app_open").catch(() => {});
  });
  // In development StrictMode runs this effect twice, so a second app_open is
  // sent; the server skips it (extra syncs are ignored on purpose).
  useEffect(() => syncOnOpen(), []);

  const goHome = () => onOpen("home");
  if (page === "data") return <DataPage onBack={goHome} onSync={startSync} />;
  if (page === "chat") return <ChatPage onBack={goHome} onSync={startSync} />;
  if (page === "memory") return <MemoryPage onBack={goHome} />;
  return (
    <Home
      onLoggedOut={onLoggedOut}
      onOpenData={() => onOpen("data")}
      onOpenChat={() => onOpen("chat")}
      onOpenMemory={() => onOpen("memory")}
    />
  );
}
