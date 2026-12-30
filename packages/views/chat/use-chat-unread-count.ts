"use client";

import { useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { useChatStore } from "@multica/core/chat";
import { chatSessionsOptions } from "@multica/core/chat/queries";
// Modified by the mouse9527/multica fork (M-733): open owner to-do cards count on the chat badge.
import { countChatBadges } from "@multica/core/chat/owner-todo-badge";
import { useAppForeground } from "../common/use-app-foreground";

/**
 * Unread replies for the navigation's Chat badge.
 *
 * The session the user is reading right now must not count: its row shows 0
 * (auto mark-read is about to clear it) and a reply landing there would flash a
 * count with no matching row. "Reading" = a session is active, a chat surface
 * shows it (`chatVisible`), and the app is in the foreground. Backgrounded, auto
 * mark-read is suppressed (MUL-4485), so the reply stays unread and must count.
 */
export function useChatUnreadCount(wsId: string | undefined, chatVisible: boolean): number {
  const { data: sessions } = useQuery({
    ...chatSessionsOptions(wsId ?? ""),
    enabled: !!wsId,
  });
  const activeSessionId = useChatStore((s) => s.activeSessionId);
  const appForeground = useAppForeground();
  const viewedSessionId = appForeground && chatVisible ? activeSessionId : null;
  return useMemo(
    () => countChatBadges(sessions, viewedSessionId),
    [sessions, viewedSessionId],
  );
}
