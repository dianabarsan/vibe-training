import { skipToken, useQuery } from "@tanstack/react-query";
import { getChat } from "../../api/chats";
import { Conversation } from "./Conversation";
import { chatKey } from "./queryKeys";
import { texts } from "./texts";

type ChatViewProps = {
  /** The saved chat to open; null for a blank chat, created on first send. */
  chatId: number | null;
};

/** Loads a saved chat, or opens a blank one (decision 6: no empty chats). */
export function ChatView({ chatId }: ChatViewProps) {
  const chat = useQuery({
    queryKey: chatKey(chatId ?? 0),
    queryFn: chatId === null ? skipToken : () => getChat(chatId),
  });

  if (chatId === null) {
    return (
      <Conversation
        initialChat={null}
        initialRows={[]}
        initialRunning={false}
      />
    );
  }
  // A failed background refetch keeps its data: don't drop the open chat.
  if (chat.isError && chat.data === undefined)
    return <p role="alert">{texts.chatFailed}</p>;
  if (chat.isPending) return <p>{texts.loading}</p>;
  return (
    <Conversation
      initialChat={chat.data}
      initialRows={chat.data.rows}
      initialRunning={chat.data.turnRunning}
    />
  );
}
