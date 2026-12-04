import { use, useState } from "react";
import { Home } from "./features/home/Home";
import { LoginForm } from "./features/login/LoginForm";

type SessionProps = {
  startedLoggedIn: Promise<boolean>;
};

type SessionState = "loggedIn" | "loggedOut";

/** Shows the login form or the home screen, starting from the session check. */
export function Session({ startedLoggedIn }: SessionProps) {
  const [session, setSession] = useState<SessionState>(
    use(startedLoggedIn) ? "loggedIn" : "loggedOut",
  );

  if (session === "loggedIn") {
    return <Home onLoggedOut={() => setSession("loggedOut")} />;
  }
  return <LoginForm onLoggedIn={() => setSession("loggedIn")} />;
}
