import { useQuery } from "@tanstack/react-query";
import { getChats } from "../../api/chats";
import type { SyncTrigger } from "../../api/data";
import { chatsKey } from "./queryKeys";
import { texts } from "./texts";

type ChatListProps = {
  /** Opens a saved chat, or a blank one for null. */
  onOpen: (chatId: number | null) => void;
  onSync: (trigger: SyncTrigger) => Promise<void>;
};

/** All chats, newest first as the server sends them, and New chat. */
export function ChatList({ onOpen, onSync }: ChatListProps) {
  const chats = useQuery({
    queryKey: chatsKey,
    queryFn: getChats,
  });

  function openNewChat() {
    // Decision 7: a new chat starts a sync. The chat page shows the sync, so
    // a failed start stays silent; a 401 still ends the session.
    onSync("new_chat").catch(() => {});
    onOpen(null);
  }

  return (
    <>
      <div className="actions">
        <button type="button" onClick={openNewChat}>
          {texts.newChat}
        </button>
      </div>
      {chats.isError && <p role="alert">{texts.listFailed}</p>}
      {chats.isPending && <p>{texts.loading}</p>}
      {chats.data?.length === 0 && <p>{texts.noChats}</p>}
      {chats.data !== undefined && chats.data.length > 0 && (
        <ul aria-label={texts.chatsLabel} className="chat-list">
          {chats.data.map((chat) => (
            <li key={chat.id}>
              <button type="button" onClick={() => onOpen(chat.id)}>
                {chat.title}
              </button>
            </li>
          ))}
        </ul>
      )}
    </>
  );
}
