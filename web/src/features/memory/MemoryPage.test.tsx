import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, test, vi } from "vitest";
import { isLlmConnected, RefusedError } from "../../api/chats";
import {
  deleteEntry,
  getMemory,
  getVersions,
  saveAboutMe,
  splitAgain,
  updateEntry,
  type AboutMe,
  type ChatEntry,
  type Memory,
} from "../../api/memory";
import { MemoryPage } from "./MemoryPage";

vi.mock("../../api/memory");
vi.mock("../../api/chats", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/chats")>()),
  isLlmConnected: vi.fn(),
}));

const aboutMe: AboutMe = {
  id: 5,
  text: "Goal: half marathon.",
  createdAt: "2026-12-09 10:14:03",
  splitStatus: "done",
  splitError: "",
  entries: [
    {
      id: 11,
      key: "goal",
      text: "Half marathon under 1:50",
      date: "2026-04-12 00:00:00",
      approx: false,
    },
    {
      id: 12,
      key: "injury",
      text: "Sore knee since March",
      date: "2026-03-01 00:00:00",
      approx: true,
    },
    {
      id: 13,
      key: "club",
      text: "Runs with a club",
      date: null,
      approx: false,
    },
  ],
};

const chatEntry: ChatEntry = {
  id: 7,
  key: "easy_target",
  kind: "coach_note",
  text: "Easy pace 6:00/km",
  reason: "HR falling at the same pace",
  date: "2026-11-20 19:05:42",
  approx: false,
};

function givenMemory(memory: Partial<Memory> = {}, isConnected = true) {
  vi.mocked(getMemory).mockResolvedValue({
    aboutMe,
    chatEntries: [chatEntry],
    ...memory,
  });
  vi.mocked(isLlmConnected).mockResolvedValue(isConnected);
}

function renderPage(onBack = vi.fn()) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      <MemoryPage onBack={onBack} />
    </QueryClientProvider>,
  );
  return { onBack, client };
}

beforeEach(() => {
  vi.mocked(getVersions).mockResolvedValue([
    { id: 5, text: "Goal: half marathon.", createdAt: "2026-12-09 10:14:03" },
    { id: 2, text: "Just started.", createdAt: "2026-12-01 08:00:00" },
  ]);
  vi.mocked(saveAboutMe).mockResolvedValue();
  vi.mocked(splitAgain).mockResolvedValue();
  vi.mocked(updateEntry).mockResolvedValue();
  vi.mocked(deleteEntry).mockResolvedValue();
});

test("Back goes home", async () => {
  givenMemory();
  const { onBack } = renderPage();

  await userEvent.click(screen.getByRole("button", { name: "Back" }));

  expect(onBack).toHaveBeenCalledOnce();
});

test("a refetch with a newer version shows its text", async () => {
  givenMemory();
  const { client } = renderPage();
  expect(await screen.findByRole("textbox", { name: "About me" })).toHaveValue(
    "Goal: half marathon.",
  );

  givenMemory({ aboutMe: { ...aboutMe, id: 6, text: "Goal: marathon." } });
  await client.invalidateQueries();

  expect(
    await screen.findByDisplayValue("Goal: marathon."),
  ).toBeInTheDocument();
});

test("shows loading, then a failure message", async () => {
  vi.mocked(getMemory).mockRejectedValue(new Error("down"));
  vi.mocked(isLlmConnected).mockResolvedValue(true);
  renderPage();

  expect(screen.getByText("Loading…")).toBeInTheDocument();
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Couldn't load memory",
  );
});

test("shows the block text and its read-only entries", async () => {
  givenMemory();
  renderPage();

  expect(await screen.findByRole("textbox", { name: "About me" })).toHaveValue(
    "Goal: half marathon.",
  );
  const entries = screen.getByRole("list", { name: "From about me" });
  const items = within(entries).getAllByRole("listitem");
  expect(items).toHaveLength(3);
  expect(items[0]).toHaveTextContent("goal");
  expect(items[0]).toHaveTextContent("Half marathon under 1:50");
  expect(items[0]).toHaveTextContent("2026-04-12");
  expect(items[1]).toHaveTextContent("2026-03-01 (approx)");
  expect(items[2]).not.toHaveTextContent("approx");
  expect(within(entries).queryByRole("button")).not.toBeInTheDocument();
});

test("shows an empty box before the first save", async () => {
  givenMemory({ aboutMe: null, chatEntries: [] });
  renderPage();

  expect(await screen.findByRole("textbox", { name: "About me" })).toHaveValue(
    "",
  );
  expect(screen.getByText("0 entries")).toBeInTheDocument();
  expect(screen.queryByText(/split/i)).not.toBeInTheDocument();
});

test("counts both lists", async () => {
  givenMemory();
  renderPage();

  expect(await screen.findByText("4 entries")).toBeInTheDocument();
});

test("counts a single entry in the singular", async () => {
  givenMemory({ aboutMe: null });
  renderPage();

  expect(await screen.findByText("1 entry")).toBeInTheDocument();
});

test("Save sends the text and reloads", async () => {
  givenMemory();
  renderPage();
  const box = await screen.findByRole("textbox", { name: "About me" });

  await userEvent.clear(box);
  await userEvent.type(box, "New text");
  await userEvent.click(screen.getByRole("button", { name: "Save" }));

  expect(saveAboutMe).toHaveBeenCalledWith("New text");
  await vi.waitFor(() => expect(getMemory).toHaveBeenCalledTimes(2));
});

test("a failed Save says so", async () => {
  givenMemory();
  vi.mocked(saveAboutMe).mockRejectedValue(new Error("down"));
  renderPage();

  await userEvent.click(await screen.findByRole("button", { name: "Save" }));

  expect(await screen.findByRole("alert")).toHaveTextContent("Couldn't save");
});

test("a done split shows no split state", async () => {
  givenMemory();
  renderPage();

  await screen.findByRole("textbox", { name: "About me" });
  expect(screen.queryByText(/split/i)).not.toBeInTheDocument();
});

test("a pending split with a key says Splitting…", async () => {
  givenMemory({ aboutMe: { ...aboutMe, splitStatus: "pending" } });
  renderPage();

  expect(await screen.findByText("Splitting…")).toBeInTheDocument();
});

test("a pending split without a key says the LLM is not connected", async () => {
  givenMemory({ aboutMe: { ...aboutMe, splitStatus: "pending" } }, false);
  renderPage();

  expect(
    await screen.findByText("not split yet: LLM not connected"),
  ).toBeInTheDocument();
  expect(screen.queryByText("Splitting…")).not.toBeInTheDocument();
});

test("a pending split says Splitting… while the LLM status is unknown", async () => {
  givenMemory({ aboutMe: { ...aboutMe, splitStatus: "pending" } });
  vi.mocked(isLlmConnected).mockReturnValue(new Promise(() => {}));
  renderPage();

  expect(await screen.findByText("Splitting…")).toBeInTheDocument();
  expect(screen.queryByText(/not connected/)).not.toBeInTheDocument();
});

const failedBlock: AboutMe = {
  ...aboutMe,
  splitStatus: "failed",
  splitError: "the model sent bad entries",
};

test("a failed split shows its message and Split again calls the route", async () => {
  givenMemory({ aboutMe: failedBlock });
  renderPage();

  expect(
    await screen.findByText("split failed: the model sent bad entries"),
  ).toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "Split again" }));

  expect(splitAgain).toHaveBeenCalledOnce();
  await vi.waitFor(() => expect(getMemory).toHaveBeenCalledTimes(2));
});

test("a failed Split again says so", async () => {
  givenMemory({ aboutMe: failedBlock });
  vi.mocked(splitAgain).mockRejectedValue(new Error("409"));
  renderPage();

  await userEvent.click(
    await screen.findByRole("button", { name: "Split again" }),
  );

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Couldn't start the split",
  );
});

test("a failed split without a key has no Split again", async () => {
  givenMemory({ aboutMe: failedBlock }, false);
  renderPage();

  expect(
    await screen.findByText("split failed: the model sent bad entries"),
  ).toBeInTheDocument();
  expect(
    screen.queryByRole("button", { name: "Split again" }),
  ).not.toBeInTheDocument();
});

test("shows a chat entry with its kind, reason and date", async () => {
  givenMemory();
  renderPage();

  const list = await screen.findByRole("list", { name: "From chat" });
  const item = within(list).getByRole("listitem");
  expect(item).toHaveTextContent("easy_target");
  expect(item).toHaveTextContent("coach note");
  expect(item).toHaveTextContent("Easy pace 6:00/km");
  expect(item).toHaveTextContent("HR falling at the same pace");
  expect(item).toHaveTextContent("2026-11-20 19:05:42");
});

test("a fact without a reason or date shows neither", async () => {
  givenMemory({
    chatEntries: [
      { ...chatEntry, kind: "fact", reason: "", date: null, approx: false },
    ],
  });
  renderPage();

  const item = within(
    await screen.findByRole("list", { name: "From chat" }),
  ).getByRole("listitem");
  expect(item).toHaveTextContent("fact");
  expect(item).not.toHaveTextContent("Reason");
});

test("Delete calls the route and reloads", async () => {
  givenMemory();
  renderPage();

  await userEvent.click(await screen.findByRole("button", { name: "Delete" }));

  expect(deleteEntry).toHaveBeenCalledWith(7);
  await vi.waitFor(() => expect(getMemory).toHaveBeenCalledTimes(2));
});

test("a failed Delete says so", async () => {
  givenMemory();
  vi.mocked(deleteEntry).mockRejectedValue(new Error("down"));
  renderPage();

  await userEvent.click(await screen.findByRole("button", { name: "Delete" }));

  expect(await screen.findByRole("alert")).toHaveTextContent("Couldn't delete");
});

async function openEdit() {
  givenMemory();
  renderPage();
  await userEvent.click(await screen.findByRole("button", { name: "Edit" }));
}

test("Edit sends text, reason, date, approx and archive reason", async () => {
  await openEdit();

  const text = screen.getByRole("textbox", { name: "Text" });
  expect(text).toHaveValue("Easy pace 6:00/km");
  expect(screen.getByRole("textbox", { name: "Reason" })).toHaveValue(
    "HR falling at the same pace",
  );
  expect(screen.getByRole("textbox", { name: "Date" })).toHaveValue(
    "2026-11-20 19:05:42",
  );
  await userEvent.clear(text);
  await userEvent.type(text, "Easy pace 6:10/km");
  await userEvent.click(screen.getByRole("checkbox", { name: "Approximate" }));
  await userEvent.type(
    screen.getByRole("textbox", { name: "Why change it" }),
    "pace was off",
  );
  await userEvent.click(screen.getByRole("button", { name: "Save entry" }));

  expect(updateEntry).toHaveBeenCalledWith(7, {
    text: "Easy pace 6:10/km",
    reason: "HR falling at the same pace",
    date: "2026-11-20 19:05:42",
    approx: true,
    archiveReason: "pace was off",
  });
  await vi.waitFor(() => expect(getMemory).toHaveBeenCalledTimes(2));
  expect(
    screen.queryByRole("textbox", { name: "Text" }),
  ).not.toBeInTheDocument();
});

test("an undated entry edits with an empty date", async () => {
  givenMemory({ chatEntries: [{ ...chatEntry, date: null }] });
  renderPage();

  await userEvent.click(await screen.findByRole("button", { name: "Edit" }));

  expect(screen.getByRole("textbox", { name: "Date" })).toHaveValue("");
});

test("a refused edit shows the server's message and stays open", async () => {
  vi.mocked(updateEntry).mockRejectedValue(
    new RefusedError("/api/memory/7", "approx needs a date"),
  );
  await openEdit();

  await userEvent.click(screen.getByRole("button", { name: "Save entry" }));

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "approx needs a date",
  );
  expect(screen.getByRole("textbox", { name: "Text" })).toBeInTheDocument();
});

test("a failed edit says so", async () => {
  vi.mocked(updateEntry).mockRejectedValue(new Error("down"));
  await openEdit();

  await userEvent.click(screen.getByRole("button", { name: "Save entry" }));

  expect(await screen.findByRole("alert")).toHaveTextContent("Couldn't save");
});

test("Cancel closes the edit form without saving", async () => {
  await openEdit();

  await userEvent.click(screen.getByRole("button", { name: "Cancel" }));

  expect(updateEntry).not.toHaveBeenCalled();
  expect(
    screen.queryByRole("textbox", { name: "Text" }),
  ).not.toBeInTheDocument();
});

test("lists block versions newest first with dates", async () => {
  givenMemory();
  renderPage();

  const list = await screen.findByRole("list", { name: "Versions" });
  const items = within(list).getAllByRole("listitem");
  expect(items).toHaveLength(2);
  expect(items[0]).toHaveTextContent("2026-12-09 10:14:03");
  expect(items[0]).toHaveTextContent("Goal: half marathon.");
  expect(items[1]).toHaveTextContent("2026-12-01 08:00:00");
});

test("a failed versions load says so", async () => {
  givenMemory();
  vi.mocked(getVersions).mockRejectedValue(new Error("down"));
  renderPage();

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Couldn't load the versions",
  );
});
