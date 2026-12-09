// The Chat page's visible texts. They are provisional (plan decision 28: the
// UI will likely change), so they live here together, easy to change.

export const texts = {
  title: "Chat",
  back: "Back",
  newChat: "New chat",
  chatsLabel: "Chats",
  noChats: "No chats yet.",
  loading: "Loading…",
  listFailed: "Couldn't load the chats. Try again later.",
  chatFailed: "Couldn't load this chat. Try again later.",
  blankChat: "New chat",
  messagesLabel: "Messages",
  messageLabel: "Message",
  send: "Send",
  sending: "Sending…",
  sendFailed: "Couldn't send. Try again.",
  thinking: "Thinking…",
  oldData: "(old data)",
  error: "Error:",
  toolError: "– error:",
  syncing: "Syncing…",
  throttled: (retryClock: string) =>
    `Garmin is throttling, retrying ${retryClock}`,
  stopSync: "Stop sync and use old data",
  stopFailed: "Couldn't stop the sync. Try again.",
  notConnected: "LLM not connected: set LLM_API_KEY",
};
