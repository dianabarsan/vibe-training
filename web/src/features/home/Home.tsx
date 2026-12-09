import { useActionState } from "react";
import { logout } from "../../api/client";
import { SubmitButton } from "../../components/SubmitButton";

type HomeProps = {
  onLoggedOut: () => void;
  onOpenData: () => void;
  onOpenChat: () => void;
  onOpenMemory: () => void;
};

/** Placeholder home screen until the real dashboard exists. */
export function Home({
  onLoggedOut,
  onOpenData,
  onOpenChat,
  onOpenMemory,
}: HomeProps) {
  const [failed, submit, isPending] = useActionState(async () => {
    try {
      await logout();
    } catch {
      return true;
    }
    onLoggedOut();
    return false;
  }, false);

  return (
    <main>
      <h1>You're logged in</h1>
      <button type="button" onClick={onOpenData}>
        Data
      </button>
      <button type="button" onClick={onOpenChat}>
        Chat
      </button>
      <button type="button" onClick={onOpenMemory}>
        Memory
      </button>
      <form action={submit}>
        <SubmitButton label="Log out" busyLabel="Logging out…" />
        {/* Hidden while pending so a repeated failure is announced again. */}
        {failed && !isPending && (
          <p role="alert">
            Couldn't log out. Check your connection and try again.
          </p>
        )}
      </form>
    </main>
  );
}
