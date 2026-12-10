import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { deleteEntry, type ChatEntry } from "../../api/memory";
import { EditEntryForm } from "./EditEntryForm";
import { showDate } from "./entryDate";
import { memoryKey } from "./queryKeys";
import { texts } from "./texts";

type ChatEntryItemProps = {
  entry: ChatEntry;
};

/** One chat entry with Edit and Delete; Edit swaps in the edit form. */
export function ChatEntryItem({ entry }: ChatEntryItemProps) {
  const queryClient = useQueryClient();
  const [isEditing, setIsEditing] = useState(false);
  const remove = useMutation({
    mutationFn: () => deleteEntry(entry.id),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: memoryKey }),
  });

  if (isEditing)
    return (
      <li>
        <EditEntryForm entry={entry} onDone={() => setIsEditing(false)} />
      </li>
    );
  return (
    <li>
      <strong>{entry.key}</strong> (
      {entry.kind === "coach_note" ? texts.coachNote : texts.fact}):{" "}
      {entry.text}
      {entry.reason !== "" && (
        <p>
          {texts.reason}: {entry.reason}
        </p>
      )}
      {entry.date !== null && (
        <p>
          <time>{showDate(entry.date)}</time>
          {entry.approx && ` ${texts.approx}`}
        </p>
      )}
      <button type="button" onClick={() => setIsEditing(true)}>
        {texts.edit}
      </button>
      <button
        type="button"
        disabled={remove.isPending}
        onClick={() => remove.mutate()}
      >
        {texts.delete}
      </button>
      {remove.isError && <p role="alert">{texts.deleteFailed}</p>}
    </li>
  );
}
