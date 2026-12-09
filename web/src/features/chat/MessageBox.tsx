import { useActionState, useState } from "react";
import { RefusedError } from "../../api/chats";
import { SubmitButton } from "../../components/SubmitButton";
import { texts } from "./texts";

type MessageBoxProps = {
  /** Sends text; rejects with RefusedError when the server says why not. */
  onSend: (text: string) => Promise<void>;
  /** The whole box is off (the LLM is not connected). */
  isDisabled: boolean;
  /** False while a sync runs: typing works, Send doesn't (decision 23). */
  canSend: boolean;
};

/** The message field and Send. It stays usable while a turn runs (N4). */
export function MessageBox({ onSend, isDisabled, canSend }: MessageBoxProps) {
  // Controlled, so a failed send keeps what was typed.
  const [text, setText] = useState("");
  const [failure, send, isPending] = useActionState(async () => {
    // The server refuses blank text anyway; don't send it.
    if (text.trim() === "") return null;
    const sent = text;
    try {
      await onSend(sent);
    } catch (error) {
      return error instanceof RefusedError ? error.reason : texts.sendFailed;
    }
    // Keep anything typed while the send was in flight.
    setText((current) => (current === sent ? "" : current));
    return null;
  }, null);

  return (
    <form action={send} className="message-box">
      <label>
        {texts.messageLabel}
        <textarea
          value={text}
          onChange={(event) => setText(event.target.value)}
          disabled={isDisabled}
          required
        />
      </label>
      <SubmitButton
        label={texts.send}
        busyLabel={texts.sending}
        isDisabled={isDisabled || !canSend}
      />
      {/* Hidden while pending so a repeated failure is announced again. */}
      {failure !== null && !isPending && <p role="alert">{failure}</p>}
    </form>
  );
}
