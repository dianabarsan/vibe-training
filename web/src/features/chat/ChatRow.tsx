import Markdown from "react-markdown";
import remarkGfm from "remark-gfm";
import type { Row } from "../../api/chats";
import { actionLine } from "./rowText";
import { texts } from "./texts";

type ChatRowProps = {
  row: Row;
  /** Text the model wrote alongside tool calls, shown as a grey side note. */
  isInBetween: boolean;
};

const remarkPlugins = [remarkGfm];

/** One saved row: a message, a reply, an action line or an error. */
export function ChatRow({ row, isInBetween }: ChatRowProps) {
  // An assistant row with only tool calls: its action lines show instead.
  if (row.role === "assistant" && row.content === "" && !row.isError)
    return null;
  return (
    <li className={`chat-row chat-row-${row.role}`}>
      <RowBody row={row} isInBetween={isInBetween} />
      {row.isError && row.role !== "tool" && (
        <p>
          {texts.error} {row.errorMessage}
        </p>
      )}
      {!row.dataFresh && <small> {texts.oldData}</small>}
    </li>
  );
}

function RowBody({ row, isInBetween }: ChatRowProps) {
  if (row.role === "tool") {
    return (
      <small>
        {actionLine(row.toolName, row.toolArgs, row.isError)}
        {row.isError && ` ${texts.toolError} ${row.errorMessage}`}
      </small>
    );
  }
  if (row.content === "") return null;
  if (row.role === "user") return <p>{row.content}</p>;
  if (isInBetween) return <small>{row.content}</small>;
  // react-markdown never renders raw HTML (no rehype-raw), so a <script> in a
  // reply stays text (decision 2).
  return <Markdown remarkPlugins={remarkPlugins}>{row.content}</Markdown>;
}
