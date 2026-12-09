import { useEffect, useEffectEvent, useState } from "react";
import { chatStreamUrl, parseRow, parseTurn, type Row } from "../../api/chats";

type ChatStream = {
  /** The chat's rows in seq order, each seq once. */
  rows: Row[];
  isTurnRunning: boolean;
};

function withRow(rows: Row[], row: Row): Row[] {
  if (rows.some((known) => known.seq === row.seq)) return rows;
  return [...rows, row].toSorted((first, second) => first.seq - second.seq);
}

/**
 * Follows a chat's live stream, starting from the rows and turn state the
 * page already has. Nothing opens while chatId is null (a chat not created
 * yet). Recovery is EventSource's own: it reconnects and resends the last
 * event id (the seq), so the server sends only later rows. A 500 on open ends
 * the stream; errors are only logged (plan decision 25).
 */
export function useChatStream(
  chatId: number | null,
  initialRows: Row[],
  initialRunning: boolean,
): ChatStream {
  const [rows, setRows] = useState(initialRows);
  const [isTurnRunning, setIsTurnRunning] = useState(initialRunning);
  const lastSeq = useEffectEvent(() => rows.at(-1)?.seq ?? 0);

  useEffect(() => {
    if (chatId === null) return;
    const source = new EventSource(chatStreamUrl(chatId, lastSeq()));
    source.addEventListener("row", (event: MessageEvent<string>) => {
      const row = parseRow(event.data);
      if (row === null) {
        console.error(`chat ${chatId}: bad row event`, event.data);
        return;
      }
      setRows((current) => withRow(current, row));
    });
    source.addEventListener("turn", (event: MessageEvent<string>) => {
      const running = parseTurn(event.data);
      if (running === null) {
        console.error(`chat ${chatId}: bad turn event`, event.data);
        return;
      }
      setIsTurnRunning(running);
    });
    source.addEventListener("error", () => {
      console.error(`chat ${chatId}: stream failed`);
    });
    return () => source.close();
  }, [chatId]);

  return { rows, isTurnRunning };
}
