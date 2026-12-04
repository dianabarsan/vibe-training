import { use, useState } from "react";
import { DataPage } from "./features/data/DataPage";
import { Home } from "./features/home/Home";
import { LoginForm } from "./features/login/LoginForm";

type SessionProps = {
  startedLoggedIn: Promise<boolean>;
};

type SessionState = "home" | "data" | "loggedOut";

/** Shows the login form, home or the Data page, starting from the session check. */
export function Session({ startedLoggedIn }: SessionProps) {
  const [session, setSession] = useState<SessionState>(
    use(startedLoggedIn) ? "home" : "loggedOut",
  );

  if (session === "data") {
    return <DataPage onBack={() => setSession("home")} />;
  }
  if (session === "home") {
    return (
      <Home
        onLoggedOut={() => setSession("loggedOut")}
        onOpenData={() => setSession("data")}
      />
    );
  }
  return <LoginForm onLoggedIn={() => setSession("home")} />;
}
