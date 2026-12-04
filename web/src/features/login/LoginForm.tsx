import { useActionState } from "react";
import { login, type LoginResult } from "../../api/client";
import { SubmitButton } from "../../components/SubmitButton";

type LoginError = Exclude<LoginResult, "ok"> | "network";

const errorMessages: Record<LoginError, string> = {
  wrong: "Wrong password.",
  limited: "Too many attempts. Wait a while and try again.",
  unexpected: "Something went wrong. Try again.",
  network: "Couldn't reach the server. Check your connection and try again.",
};

type LoginFormProps = {
  onLoggedIn: () => void;
  /** Shown above the form, e.g. after the session ended. */
  notice?: string;
};

/** Asks for the password and reports a successful login. */
export function LoginForm({ onLoggedIn, notice }: LoginFormProps) {
  const [error, submit, isPending] = useActionState(
    async (_previous: LoginError | null, form: FormData) => {
      let result;
      try {
        // The only field is a text input, so the entry is always a string.
        result = await login(form.get("password") as string);
      } catch {
        // login rejects only when fetch does: the server was not reached.
        return "network";
      }
      if (result !== "ok") return result;
      onLoggedIn();
      return null;
    },
    null,
  );

  return (
    <main>
      <h1>Vibe Training</h1>
      {notice && <p role="alert">{notice}</p>}
      <form action={submit}>
        <label htmlFor="password">Password</label>
        <input
          id="password"
          name="password"
          type="password"
          autoComplete="current-password"
          required
        />
        <SubmitButton label="Log in" busyLabel="Logging in…" />
        {/* Hidden while pending so a repeated error is announced again. */}
        {error && !isPending && <p role="alert">{errorMessages[error]}</p>}
      </form>
    </main>
  );
}
