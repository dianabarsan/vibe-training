import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { saveAboutMe, splitAgain, type AboutMe } from "../../api/memory";
import { showDate } from "./entryDate";
import { memoryKey } from "./queryKeys";
import { texts } from "./texts";

type AboutMeBlockProps = {
  aboutMe: AboutMe | null;
  /** Whether an LLM key is set; undefined while that is not known yet. */
  isConnected: boolean | undefined;
};

/** The about-me text box, the state of its split, and the entries it made. */
export function AboutMeBlock({ aboutMe, isConnected }: AboutMeBlockProps) {
  const queryClient = useQueryClient();
  const reload = () => queryClient.invalidateQueries({ queryKey: memoryKey });
  // Controlled, so a failed save keeps what was typed.
  const [text, setText] = useState(aboutMe?.text ?? "");
  const save = useMutation({
    mutationFn: () => saveAboutMe(text),
    onSuccess: reload,
  });
  const split = useMutation({ mutationFn: splitAgain, onSuccess: reload });

  return (
    <section>
      <label>
        {texts.aboutMeLabel}
        <textarea
          value={text}
          onChange={(event) => setText(event.target.value)}
        />
      </label>
      <button
        type="button"
        disabled={save.isPending}
        onClick={() => save.mutate()}
      >
        {texts.save}
      </button>
      {save.isError && <p role="alert">{texts.saveFailed}</p>}
      {aboutMe?.splitStatus === "pending" && (
        <p>{isConnected === false ? texts.notSplitYet : texts.splitting}</p>
      )}
      {aboutMe?.splitStatus === "failed" && (
        <>
          <p>{texts.splitFailed(aboutMe.splitError)}</p>
          {isConnected === true && (
            <button
              type="button"
              disabled={split.isPending}
              onClick={() => split.mutate()}
            >
              {texts.splitAgain}
            </button>
          )}
          {split.isError && <p role="alert">{texts.splitAgainFailed}</p>}
        </>
      )}
      <h2>{texts.fromAboutMe}</h2>
      <ul aria-label={texts.fromAboutMe}>
        {aboutMe?.entries.map((entry) => (
          <li key={entry.id}>
            <strong>{entry.key}</strong>: {entry.text}
            {entry.date !== null && (
              <>
                {" "}
                <time>{showDate(entry.date)}</time>
                {entry.approx && ` ${texts.approx}`}
              </>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}
