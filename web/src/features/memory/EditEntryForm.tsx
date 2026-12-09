import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { RefusedError } from "../../api/chats";
import { updateEntry, type ChatEntry } from "../../api/memory";
import { memoryKey } from "./queryKeys";
import { texts } from "./texts";

type EditEntryFormProps = {
  entry: ChatEntry;
  onDone: () => void;
};

/** Changes a chat entry's text, reason, date and approx (decision 24). */
export function EditEntryForm({ entry, onDone }: EditEntryFormProps) {
  const queryClient = useQueryClient();
  const [text, setText] = useState(entry.text);
  const [reason, setReason] = useState(entry.reason);
  const [date, setDate] = useState(entry.date ?? "");
  const [approx, setApprox] = useState(entry.approx);
  const [archiveReason, setArchiveReason] = useState("");
  const save = useMutation({
    mutationFn: () =>
      updateEntry(entry.id, { text, reason, date, approx, archiveReason }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: memoryKey });
      onDone();
    },
  });

  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate();
      }}
    >
      <p>
        <strong>{entry.key}</strong>
      </p>
      <label>
        {texts.textLabel}
        <textarea
          value={text}
          onChange={(event) => setText(event.target.value)}
        />
      </label>
      <label>
        {texts.reasonLabel}
        <input
          value={reason}
          onChange={(event) => setReason(event.target.value)}
        />
      </label>
      <label>
        {texts.dateLabel}
        <input
          value={date}
          placeholder={texts.dateHint}
          onChange={(event) => setDate(event.target.value)}
        />
      </label>
      <label>
        <input
          type="checkbox"
          checked={approx}
          onChange={(event) => setApprox(event.target.checked)}
        />
        {texts.approxLabel}
      </label>
      <label>
        {texts.archiveReasonLabel}
        <input
          value={archiveReason}
          onChange={(event) => setArchiveReason(event.target.value)}
        />
      </label>
      <button type="submit" disabled={save.isPending}>
        {texts.saveEntry}
      </button>
      <button type="button" onClick={onDone}>
        {texts.cancel}
      </button>
      {save.isError && (
        <p role="alert">
          {save.error instanceof RefusedError
            ? save.error.reason
            : texts.saveFailed}
        </p>
      )}
    </form>
  );
}
