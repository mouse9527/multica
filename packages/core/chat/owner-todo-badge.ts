// Added by the mouse9527/multica fork: open owner to-do cards keep a chat's badge lit (M-733).
//
// A Super Agent chat on the to-do book's rules asks the owner only through
// cards on its to-do bar; replies no longer list what is open. So while a
// card is open the chat keeps its badge, showing the number of open cards,
// even after the owner opens the chat and reads every message. A decision or
// a withdrawal takes one off (the server announces chat:owner_todo and the
// list is read again); with none open the badge is the unread count again.
//
// The server sends `owner_todo_open` only for chats on the book's rules, so
// every other chat, and every chat with the flag off, keeps the upstream
// badge. It sends it for archived chats too, so a chat restored elsewhere
// shows its count from the cached row; it is ignored while the chat is
// archived. Pure functions, so every surface counts the same way.

import type { ChatSession } from "../types/chat";

type BadgeSession = Pick<ChatSession, "status" | "has_unread" | "unread_count" | "owner_todo_open">;

/** Cards in the chat's to-do book still waiting for the owner's choice. */
export function chatOpenOwnerTodos(session: Pick<ChatSession, "status" | "owner_todo_open">): number {
  if (session.status === "archived") return 0;
  const open = session.owner_todo_open ?? 0;
  return open > 0 ? open : 0;
}

/**
 * The number on a chat's badge. `viewed` is true while a chat surface shows
 * this chat: its unread messages are about to be marked read, so they do not
 * count, but its open cards still do.
 */
export function chatBadgeCount(session: BadgeSession, viewed = false): number {
  const open = chatOpenOwnerTodos(session);
  if (open > 0) return open;
  return viewed ? 0 : (session.unread_count ?? 0);
}

/** Whether a chat shows its badge (or unread dot). */
export function chatShowsBadge(session: BadgeSession, viewed = false): boolean {
  return chatOpenOwnerTodos(session) > 0 || (!viewed && session.has_unread);
}

/**
 * countUnreadChatMessages with open cards: the aggregate chat badge of the
 * web and desktop sidebar and dock. Each chat adds its own badge number, so a
 * chat with open cards adds its open cards, the viewed one included. Mobile
 * keeps countUnreadChatMessages until it shows the to-do bar.
 */
export function countChatBadges(
  sessions: readonly (BadgeSession & Pick<ChatSession, "id">)[] | undefined,
  viewedSessionId?: string | null,
): number {
  if (!sessions) return 0;
  return sessions.reduce((sum, s) => sum + chatBadgeCount(s, s.id === viewedSessionId), 0);
}
