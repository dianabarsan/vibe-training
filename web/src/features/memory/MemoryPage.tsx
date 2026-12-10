import { useQuery } from "@tanstack/react-query";
import { isLlmConnected } from "../../api/chats";
import { getMemory, getVersions } from "../../api/memory";
import { llmStatusKey } from "../chat/queryKeys";
import { AboutMeBlock } from "./AboutMeBlock";
import { ChatEntryItem } from "./ChatEntryItem";
import { memoryKey, versionsKey } from "./queryKeys";
import { texts } from "./texts";

type MemoryPageProps = {
  onBack: () => void;
};

/** What the app remembers: the about-me block, its entries, and chat entries. */
export function MemoryPage({ onBack }: MemoryPageProps) {
  const memory = useQuery({ queryKey: memoryKey, queryFn: getMemory });
  const versions = useQuery({ queryKey: versionsKey, queryFn: getVersions });
  const llm = useQuery({ queryKey: llmStatusKey, queryFn: isLlmConnected });
  const data = memory.data;

  return (
    <main>
      <header className="page-header">
        <h1>{texts.title}</h1>
        <button type="button" onClick={onBack}>
          {texts.back}
        </button>
      </header>
      {memory.isError && <p role="alert">{texts.loadFailed}</p>}
      {memory.isPending && <p>{texts.loading}</p>}
      {data !== undefined && (
        <>
          <p>
            {texts.count(
              (data.aboutMe?.entries.length ?? 0) + data.chatEntries.length,
            )}
          </p>
          <AboutMeBlock
            key={data.aboutMe?.id ?? 0}
            aboutMe={data.aboutMe}
            isConnected={llm.data}
          />
          <h2>{texts.fromChat}</h2>
          <ul aria-label={texts.fromChat}>
            {data.chatEntries.map((entry) => (
              <ChatEntryItem key={entry.id} entry={entry} />
            ))}
          </ul>
        </>
      )}
      {versions.isError && <p role="alert">{texts.versionsFailed}</p>}
      {versions.data !== undefined && versions.data.length > 0 && (
        <section>
          <h2>{texts.pastVersions}</h2>
          <ul aria-label={texts.pastVersions}>
            {versions.data.map((version) => (
              <li key={version.id}>
                <time>{version.createdAt}</time>
                <p>{version.text}</p>
              </li>
            ))}
          </ul>
        </section>
      )}
    </main>
  );
}
