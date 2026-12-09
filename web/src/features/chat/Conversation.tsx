import { useMutation, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import {
  isLlmConnected,
  sendMessage,
  startChat,
  type ChatSummary,
  type Row,
} from "../../api/chats";
import { useStatus } from "../data/useStatus";
import { ChatRow } from "./ChatRow";
import { MessageBox } from "./MessageBox";
import { llmStatusKey } from "./queryKeys";
import { isInBetween } from "./rowText";
import { SyncLine } from "./SyncLine";
import { texts } from "./texts";
import { useChatStream } from "./useChatStream";

type ConversationProps = {
  /** The saved chat; null until the first send creates it. */
  initialChat: Pick<ChatSummary, "id" | "title"> | null;
  initialRows: Row[];
  initialRunning: boolean;
};

/** An open chat: its rows, the live stream, the sync line and the box. */
export function Conversation({
  initialChat,
  initialRows,
  initialRunning,
}: ConversationProps) {
  const [chat, setChat] = useState(initialChat);
  const { rows, isTurnRunning } = useChatStream(
    chat?.id ?? null,
    initialRows,
    initialRunning,
  );
  const status = useStatus();
  const llm = useQuery({
    queryKey: llmStatusKey,
    queryFn: isLlmConnected,
  });
  // Decision 23: no sending while a sync runs, so no answers from old data.
  const isSyncing =
    status.data?.state === "syncing" || status.data?.state === "throttled";
  const isConnected = llm.data !== false;

  // Decision 9: the first message creates the chat; the stream opens once
  // it has an id. Later messages join the chat (and its running turn).
  // A mutation, so a 401 reaches the query client and ends the session.
  const send = useMutation({
    mutationFn: async (text: string) => {
      if (chat === null) {
        setChat(await startChat(text));
        return;
      }
      await sendMessage(chat.id, text);
    },
  });

  return (
    <section className="chat">
      <h2>{chat?.title ?? texts.blankChat}</h2>
      <div role="log" aria-label={texts.messagesLabel}>
        <ul className="chat-rows">
          {rows.map((row, index) => (
            <ChatRow
              key={row.seq}
              row={row}
              isInBetween={isInBetween(rows, index)}
            />
          ))}
        </ul>
      </div>
      {/* Always mounted, so screen readers announce the text changing. */}
      <p role="status">{isTurnRunning && <small>{texts.thinking}</small>}</p>
      {!isConnected && <p role="alert">{texts.notConnected}</p>}
      {status.data && isSyncing && <SyncLine status={status.data} />}
      <MessageBox
        onSend={send.mutateAsync}
        isDisabled={!isConnected}
        canSend={!isSyncing}
      />
    </section>
  );
}
