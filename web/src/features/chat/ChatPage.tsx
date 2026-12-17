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
type Shown = { type: "list" } | { type: "chat"; chatId: number | null };

/** Chat with the coach about the Garmin data. Back goes chat → list → home. */
export function ChatPage({ onBack, onSync }: ChatPageProps) {
  const [shown, setShown] = useState<Shown>({ type: "list" });

  return (
    <main>
      <header className="page-header">
        <h1>{texts.title}</h1>
        <button
          type="button"
          onClick={
            shown.type === "list" ? onBack : () => setShown({ type: "list" })
          }
        >
          {texts.back}
        </button>
      </header>
      {shown.type === "list" ? (
        <ChatList
          onOpen={(chatId) => setShown({ type: "chat", chatId })}
          onSync={onSync}
        />
      ) : (
        <ChatView chatId={shown.chatId} />
      )}
    </main>
  );
}
