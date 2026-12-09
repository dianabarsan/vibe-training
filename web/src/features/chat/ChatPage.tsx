import { useState } from "react";
import type { SyncTrigger } from "../../api/data";
import { ChatList } from "./ChatList";
import { ChatView } from "./ChatView";
import { texts } from "./texts";

type ChatPageProps = {
  onBack: () => void;
  onSync: (trigger: SyncTrigger) => Promise<void>;
};

/** The chat list, or an open chat; null is a blank chat not sent yet. */
type Shown = { kind: "list" } | { kind: "chat"; chatId: number | null };

/** Chat with the coach about the Garmin data. Back goes chat → list → home. */
export function ChatPage({ onBack, onSync }: ChatPageProps) {
  const [shown, setShown] = useState<Shown>({ kind: "list" });

  return (
    <main>
      <header className="page-header">
        <h1>{texts.title}</h1>
        <button
          type="button"
          onClick={
            shown.kind === "list" ? onBack : () => setShown({ kind: "list" })
          }
        >
          {texts.back}
        </button>
      </header>
      {shown.kind === "list" ? (
        <ChatList
          onOpen={(chatId) => setShown({ kind: "chat", chatId })}
          onSync={onSync}
        />
      ) : (
        <ChatView chatId={shown.chatId} />
      )}
    </main>
  );
}
