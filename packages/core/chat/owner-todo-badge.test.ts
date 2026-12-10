// @vitest-environment node
// Added by the mouse9527/multica fork: open owner to-do cards keep a chat's badge lit (M-733).

import { describe, expect, it } from "vitest";
import { ChatSessionListSchema } from "../api/schemas";
import type { ChatSession } from "../types/chat";
import { chatBadgeCount, chatOpenOwnerTodos, chatShowsBadge, countChatBadges } from "./owner-todo-badge";
import { countUnreadChatSessions } from "./queries";
import { countUnreadChatMessages } from "./unread";

function session(id: string, over: Partial<ChatSession> = {}): ChatSession {
  const unread = over.unread_count ?? 0;
  return {
    id,
    workspace_id: "ws-1",
    agent_id: "agent-1",
    creator_id: "user-1",
    title: id,
    status: "active",
    has_unread: unread > 0,
    unread_count: unread,
    created_at: "2026-12-10T00:00:00Z",
    updated_at: "2026-12-10T00:00:00Z",
    ...over,
  };
}

describe("chat badge with open owner to-do cards", () => {
  it("shows the open card count instead of unread replies, also while the chat is viewed", () => {
    const s = session("a", { unread_count: 5, owner_todo_open: 2 });
    expect(chatBadgeCount(s)).toBe(2);
    expect(chatBadgeCount(s, true)).toBe(2);
    expect(chatShowsBadge(s, true)).toBe(true);
  });

  it("falls back to the unread rule without open cards", () => {
    const s = session("a", { unread_count: 3 });
    expect(chatBadgeCount(s)).toBe(3);
    expect(chatBadgeCount(s, true)).toBe(0);
    expect(chatShowsBadge(s)).toBe(true);
    expect(chatShowsBadge(s, true)).toBe(false);
    expect(chatBadgeCount(session("b", { owner_todo_open: 0 }), true)).toBe(0);
    expect(chatShowsBadge(session("b", { owner_todo_open: 0 }), true)).toBe(false);
  });

  it("never counts the cards of an archived chat", () => {
    const s = session("a", { status: "archived", owner_todo_open: 2, unread_count: 0 });
    expect(chatOpenOwnerTodos(s)).toBe(0);
    expect(chatBadgeCount(s, true)).toBe(0);
    expect(chatShowsBadge(s)).toBe(false);
  });

  it("adds each chat's badge into the sidebar total, the viewed chat's open cards included", () => {
    const sessions = [
      session("a", { unread_count: 4, owner_todo_open: 1 }),
      session("b", { unread_count: 2 }),
      session("c", { unread_count: 7 }),
    ];
    expect(countChatBadges(sessions)).toBe(1 + 2 + 7);
    expect(countChatBadges(sessions, "a")).toBe(1 + 2 + 7);
    expect(countChatBadges(sessions, "c")).toBe(1 + 2);
    expect(countChatBadges(undefined)).toBe(0);
  });

  it("matches countUnreadChatMessages when no chat has open cards", () => {
    const sessions = [session("a", { unread_count: 4 }), session("b", { unread_count: 2 }), session("c")];
    for (const viewed of [null, "a", "b", "missing"]) {
      expect(countChatBadges(sessions, viewed)).toBe(countUnreadChatMessages(sessions, viewed));
    }
  });

  it("lights the quick-chat button for a chat with open cards and no unread reply", () => {
    expect(countUnreadChatSessions([session("a", { owner_todo_open: 1 }), session("b")])).toBe(1);
    expect(
      countUnreadChatSessions([session("a", { owner_todo_open: 1, status: "archived" })]),
    ).toBe(0);
  });
});

describe("ChatSessionListSchema owner_todo_open", () => {
  it("keeps a count and drops a malformed one without losing the row", () => {
    const parsed = ChatSessionListSchema.parse([
      { id: "a", owner_todo_open: 2 },
      { id: "b", owner_todo_open: "2" },
      { id: "c", owner_todo_open: -1 },
      { id: "d" },
    ]);
    expect(parsed.map((s) => [s.id, s.owner_todo_open])).toEqual([
      ["a", 2],
      ["b", undefined],
      ["c", undefined],
      ["d", undefined],
    ]);
  });
});
