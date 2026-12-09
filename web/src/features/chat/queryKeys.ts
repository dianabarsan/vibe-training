// Query keys of the Chat page.

export const chatsKey = ["chats"] as const;

export const chatKey = (chatId: number) => ["chats", chatId] as const;

export const llmStatusKey = ["chats", "status"] as const;
