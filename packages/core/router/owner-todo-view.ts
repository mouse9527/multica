// Added by the mouse9527/multica fork: the owner's to-do bar reported with each chat message (M-714).
//
// The agent records a choice the owner types in a Super Agent chat ("3B") only
// against what the owner's to-do bar showed when they sent it. The chat input
// takes the bar from the cache right before a send and reports it with the
// sent message's id. Kept apart from owner-todo.ts so the chat input imports
// it without the bar's hooks (`@multica/core/router/owner-todo-view`).

import type { QueryClient } from "@tanstack/react-query";
import { api } from "../api";
import type { OwnerTodoBook } from "./owner-todo";

/** The cache key of a chat's to-do book: routerKeys.all(wsId) + "owner-todos". */
export const ownerTodoKey = (wsId: string, chatId: string) => ["router", wsId, "owner-todos", chatId] as const;

/** An open card as the owner's to-do bar shows it: what a typed choice answers. */
export type OwnerTodoViewCard = { id: string; revision: number; keys: string[] };

/**
 * The open cards a book shows on the bar, or null when the bar records no
 * typed choices: not loaded, not on the book's rules, or an archived chat.
 */
export function ownerTodoViewOf(book: OwnerTodoBook | undefined): OwnerTodoViewCard[] | null {
  if (!book?.enabled || !book.book_rules || !book.chat_active) return null;
  return book.todos
    .filter((t) => t.status === "open")
    .map((t) => ({ id: t.id, revision: t.revision, keys: t.options.map((o) => o.key) }));
}

/** Tells the server what the bar showed when the owner sent a message. */
export async function postOwnerTodoView(
  wsId: string,
  chatId: string,
  messageId: string,
  cards: OwnerTodoViewCard[],
): Promise<void> {
  await api.request(`/api/router/chats/${encodeURIComponent(chatId)}/todos/view`, {
    method: "POST",
    headers: { "X-Workspace-Slug": "", "X-Workspace-ID": wsId },
    body: JSON.stringify({ message_id: messageId, cards }),
  });
}

/**
 * Takes what the chat's to-do bar shows right before the owner sends a
 * message, and returns the report to make with the sent message's id. A
 * choice typed in that message is recorded only against the revisions
 * reported here, so a "3B" typed at a card that has since changed is refused.
 * Reporting never fails the send: without a report the choice is not
 * recorded, and the owner chooses on the card.
 */
export function captureOwnerTodoView(qc: QueryClient, wsId: string, chatId: string): (messageId: string) => void {
  const cards = ownerTodoViewOf(qc.getQueryData<OwnerTodoBook>(ownerTodoKey(wsId, chatId)));
  return (messageId) => {
    if (!cards || !messageId) return;
    postOwnerTodoView(wsId, chatId, messageId, cards).catch(() => undefined);
  };
}
