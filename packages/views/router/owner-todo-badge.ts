// Added by the mouse9527/multica fork: open owner to-do cards keep a chat's badge lit (M-733).

import { useCallback } from "react";
import { chatOpenOwnerTodos } from "@multica/core/chat/owner-todo-badge";
import type { ChatSession } from "@multica/core/types";
import { useT } from "../i18n";

export type LabelledSession = Pick<ChatSession, "status" | "owner_todo_open">;

/**
 * The accessible name of a chat's badge while it counts open to-do cards
 * ("To-dos: 2"), or null while it counts unread replies and the surface keeps
 * its own label.
 */
export function useOwnerTodoBadgeLabel(): (session: LabelledSession) => string | null {
  const { t } = useT("router");
  return useCallback(
    (session: LabelledSession): string | null => {
      const open = chatOpenOwnerTodos(session);
      return open > 0 ? t(($) => $.owner_todo.summary, { n: open }) : null;
    },
    [t],
  );
}
